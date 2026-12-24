// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package tmpnet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"

	_ "embed"

	"github.com/ava-labs/avalanchego/tests/fixture/stacktrace"
	"github.com/ava-labs/avalanchego/utils/logging"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// TODO(marun) This should be configurable
	DefaultTmpnetNamespace = "tmpnet"

	KindKubeconfigContext = "kind-kind"

	// TODO(marun) Check for the presence of the context rather than string matching on this error
	missingContextMsg = `context "` + KindKubeconfigContext + `" does not exist`

	// Traefik constants.
	ingressNamespace      = "traefik"
	ingressReleaseName    = "traefik"
	ingressChartRepo      = "https://traefik.github.io/charts"
	ingressChartName      = "traefik/traefik"
	ingressChartVersion   = "41.4.0"
	ingressControllerName = "traefik"
	// This port must match scripts/kind-with-registry.sh.
	ingressNodePort       = 30791
	ingressInstallTimeout = 2 * time.Minute

	// Chaos Mesh constants
	chaosMeshNamespace      = "chaos-mesh"
	chaosMeshReleaseName    = "chaos-mesh"
	chaosMeshChartRepo      = "https://charts.chaos-mesh.org"
	chaosMeshChartName      = "chaos-mesh/chaos-mesh"
	chaosMeshChartVersion   = "2.7.2"
	chaosMeshControllerName = "chaos-controller-manager"
	chaosMeshDashboardName  = "chaos-dashboard"
	chaosMeshDashboardHost  = "chaos-mesh.localhost"

	// Chaos Mesh 2.7.2 defaults to legacy iptables, which may not be supported
	// by the host kernel. Prefer nftables when available; retain legacy support.
	chaosDaemonIPTablesScript = `if iptables-nft -t filter -L -n >/dev/null 2>&1; then
  update-alternatives --set iptables /usr/sbin/iptables-nft
elif iptables-legacy -t filter -L -n >/dev/null 2>&1; then
  update-alternatives --set iptables /usr/sbin/iptables-legacy
else
  echo "neither nft nor legacy iptables is available" >&2
  exit 1
fi
exec "$@"`
)

//go:embed yaml/tmpnet-rbac.yaml
var tmpnetRBACManifest []byte

// StartKindCluster starts a new kind cluster with integrated registry if one is not already running.
func StartKindCluster(
	ctx context.Context,
	log logging.Logger,
	configPath string,
	startMetricsCollector bool,
	startLogsCollector bool,
	installChaosMesh bool,
) error {
	if _, ok := ctx.Deadline(); !ok {
		return stacktrace.New("unable to start kind cluster with a context without a deadline")
	}

	configContext := KindKubeconfigContext

	clusterRunning, err := isKindClusterRunning(log, configPath, configContext)
	if err != nil {
		return stacktrace.Wrap(err)
	}
	if clusterRunning {
		log.Info("local kind cluster already running",
			zap.String("kubeconfig", configPath),
			zap.String("kubeconfigContext", configContext),
		)
	} else {
		log.Info("attempting to start local kind cluster",
			zap.String("kubeconfig", configPath),
			zap.String("kubeconfigContext", configContext),
		)

		cmd := exec.CommandContext(ctx, "bash", "-x", "kind-with-registry.sh")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				err = errors.Join(err, fmt.Errorf("start-kind-cluster context ended: %w", ctxErr))
			}
			return stacktrace.Errorf("failed to run kind-with-registry.sh: %w", err)
		}
	}

	clientset, err := GetClientset(log, configPath, configContext)
	if err != nil {
		return stacktrace.Wrap(err)
	}
	if err := ensureNamespace(ctx, log, clientset, DefaultTmpnetNamespace); err != nil {
		return stacktrace.Wrap(err)
	}

	// Deploy RBAC resources for tmpnet
	if err := deployRBAC(ctx, log, configPath, configContext, DefaultTmpnetNamespace); err != nil {
		return stacktrace.Errorf("failed to deploy tmpnet RBAC: %w", err)
	}

	// Create service account kubeconfig context to enable checking that RBAC permissions are sufficient
	rbacContextName := KindKubeconfigContext + "-tmpnet"
	if err := createServiceAccountKubeconfig(ctx, log, configPath, configContext, DefaultTmpnetNamespace, rbacContextName); err != nil {
		return stacktrace.Errorf("failed to create service account kubeconfig context: %w", err)
	}

	if err := deployKubeCollectors(ctx, log, configPath, configContext, startMetricsCollector, startLogsCollector); err != nil {
		return stacktrace.Errorf("failed to deploy kube collectors: %w", err)
	}

	if err := deployIngressController(ctx, log, configPath, configContext); err != nil {
		return stacktrace.Errorf("failed to deploy ingress controller: %w", err)
	}

	if err := createDefaultsConfigMap(ctx, log, configPath, configContext, DefaultTmpnetNamespace); err != nil {
		return stacktrace.Errorf("failed to create defaults ConfigMap: %w", err)
	}

	if installChaosMesh {
		if err := deployChaosMesh(ctx, log, configPath, configContext); err != nil {
			return stacktrace.Errorf("failed to deploy chaos mesh: %w", err)
		}
	}

	return nil
}

// isKindClusterRunning determines if a kind cluster is running
func isKindClusterRunning(log logging.Logger, configPath string, configContext string) (bool, error) {
	_, err := os.Stat(configPath)
	if errors.Is(err, fs.ErrNotExist) {
		log.Info("specified kubeconfig path does not exist",
			zap.String("kubeconfig", configPath),
		)
		return false, nil
	}
	if err != nil {
		return false, stacktrace.Errorf("failed to check kubeconfig path %s: %w", configPath, err)
	}

	clientset, err := GetClientset(log, configPath, configContext)
	if err != nil {
		if strings.Contains(err.Error(), missingContextMsg) {
			log.Info("specified kubeconfig context does not exist",
				zap.String("kubeconfig", configPath),
				zap.String("kubeconfigContext", configContext),
			)
			return false, nil
		} else {
			// All other errors are assumed fatal
			return false, stacktrace.Wrap(err)
		}
	}

	// Assume any errors in discovery indicate the cluster is not running
	//
	// TODO(marun) Maybe differentiate between configuration and endpoint errors?
	_, err = clientset.Discovery().ServerVersion()
	if err != nil {
		log.Info("failed to contact kubernetes cluster",
			zap.String("kubeconfig", configPath),
			zap.String("kubeconfigContext", configContext),
			zap.Error(err),
		)
		return false, nil
	}

	return true, nil
}

// ensureNamespace ensures that the specified namespace exists in cluster targeted by the clientset.
func ensureNamespace(ctx context.Context, log logging.Logger, clientset *kubernetes.Clientset, namespace string) error {
	_, err := clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err == nil {
		log.Info("namespace already exists",
			zap.String("namespace", namespace),
		)
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return stacktrace.Errorf("failed to check for namespace %s: %w", namespace, err)
	}

	log.Info("namespace not found, creating",
		zap.String("namespace", namespace),
	)
	_, err = clientset.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: namespace,
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return stacktrace.Errorf("failed to create namespace %s: %w", namespace, err)
	}
	log.Info("created namespace",
		zap.String("namespace", namespace),
	)

	return nil
}

// deployRBAC deploys the RBAC resources for tmpnet to a Kubernetes cluster.
func deployRBAC(
	ctx context.Context,
	log logging.Logger,
	configPath string,
	configContext string,
	namespace string,
) error {
	log.Info("deploying tmpnet RBAC resources",
		zap.String("namespace", namespace),
	)

	clientConfig, err := GetClientConfig(log, configPath, configContext)
	if err != nil {
		return stacktrace.Errorf("failed to get client config: %w", err)
	}
	dynamicClient, err := dynamic.NewForConfig(clientConfig)
	if err != nil {
		return stacktrace.Errorf("failed to create dynamic client: %w", err)
	}

	// Apply the RBAC manifest
	if err := applyManifest(ctx, log, dynamicClient, tmpnetRBACManifest, ""); err != nil {
		return stacktrace.Errorf("failed to apply RBAC manifest: %w", err)
	}

	log.Info("successfully deployed tmpnet RBAC resources",
		zap.String("namespace", namespace),
	)

	return nil
}

// createServiceAccountKubeconfig creates a kubeconfig that uses the tmpnet service account token.
// It only creates the context if it doesn't already exist.
// This function is called from StartKindCluster after the kubeconfig and context have been verified.
func createServiceAccountKubeconfig(
	ctx context.Context,
	log logging.Logger,
	configPath string,
	configContext string,
	namespace string,
	newContextName string,
) error {
	// Get the existing kubeconfig
	config, err := clientcmd.LoadFromFile(configPath)
	if err != nil {
		return stacktrace.Errorf("failed to load kubeconfig: %w", err)
	}

	if _, exists := config.Contexts[newContextName]; exists {
		log.Info("service account kubeconfig context exists, recreating to ensure consistency with cluster state",
			zap.String("kubeconfig", configPath),
			zap.String("context", newContextName),
			zap.String("namespace", namespace),
		)
	} else {
		log.Info("creating new service account kubeconfig context",
			zap.String("kubeconfig", configPath),
			zap.String("context", newContextName),
			zap.String("namespace", namespace),
		)
	}

	// Get the current context (already verified to exist by StartKindCluster)
	currentContext := config.Contexts[configContext]

	// Get clientset to retrieve service account token
	clientConfig, err := GetClientConfig(log, configPath, configContext)
	if err != nil {
		return stacktrace.Errorf("failed to get client config: %w", err)
	}
	clientset, err := kubernetes.NewForConfig(clientConfig)
	if err != nil {
		return stacktrace.Errorf("failed to create clientset: %w", err)
	}

	// Create a token for the service account (Kubernetes 1.24+)
	tokenRequest := &authenticationv1.TokenRequest{
		Spec: authenticationv1.TokenRequestSpec{
			// Token will be valid for 1 year
			ExpirationSeconds: new(int64(365 * 24 * 60 * 60)),
		},
	}
	token, err := clientset.CoreV1().ServiceAccounts(namespace).CreateToken(ctx, "tmpnet", tokenRequest, metav1.CreateOptions{})
	if err != nil {
		return stacktrace.Errorf("failed to create service account token: %w", err)
	}

	// Create new context with the token
	config.AuthInfos[newContextName] = &api.AuthInfo{
		Token: token.Status.Token,
	}

	// Create new context
	config.Contexts[newContextName] = &api.Context{
		Cluster:   currentContext.Cluster,
		AuthInfo:  newContextName,
		Namespace: namespace,
	}

	// Save the updated kubeconfig
	if err := clientcmd.WriteToFile(*config, configPath); err != nil {
		return stacktrace.Errorf("failed to write kubeconfig: %w", err)
	}

	log.Info("created service account kubeconfig context",
		zap.String("kubeconfig", configPath),
		zap.String("context", newContextName),
		zap.String("namespace", namespace),
	)

	return nil
}

// deployIngressController deploys the Traefik ingress controller using Helm.
func deployIngressController(ctx context.Context, log logging.Logger, configPath string, configContext string) error {
	log.Info("checking if traefik ingress controller is already running")

	isRunning, err := isIngressControllerRunning(ctx, log, configPath, configContext)
	if err != nil {
		return stacktrace.Errorf("failed to check traefik ingress controller status: %w", err)
	}
	if isRunning {
		log.Info("traefik ingress controller already running")
		return nil
	}

	log.Info("deploying traefik ingress controller using Helm")

	// Add the Traefik Helm repository.
	if err := runHelmCommand(ctx, "repo", "add", "traefik", ingressChartRepo); err != nil {
		return stacktrace.Errorf("failed to add helm repo: %w", err)
	}
	if err := runHelmCommand(ctx, "repo", "update"); err != nil {
		return stacktrace.Errorf("failed to update helm repos: %w", err)
	}

	// Install Traefik with Helm values.
	// Use NodePort 30791 on every supported platform.
	args := []string{
		"install",
		ingressReleaseName,
		ingressChartName,
		"--version", ingressChartVersion,
		"--namespace", ingressNamespace,
		"--create-namespace",
		"--wait",
		"--timeout", ingressInstallTimeout.String(),
		"--set", "service.spec.type=NodePort",
		// This port must match scripts/kind-with-registry.sh.
		"--set", fmt.Sprintf("ports.web.nodePort=%d", ingressNodePort),
		"--set", "ports.websecure.expose.default=false",
		"--set", "ingressClass.enabled=true",
		"--set", "providers.kubernetesIngress.enabled=true",
		// Publish localhost in Ingress status. Kind nodes have no external IP.
		// Do not copy node addresses from the NodePort Service.
		"--set", "providers.kubernetesIngress.publishedService.enabled=false",
		"--set", "additionalArguments={--providers.kubernetesingress.ingressendpoint.hostname=localhost}",
		"--set", "ports.web.transport.respondingTimeouts.readTimeout=600s",
		"--set", "ports.web.transport.respondingTimeouts.writeTimeout=600s",
		"--set", "ports.web.transport.respondingTimeouts.idleTimeout=600s",
		"--set", "metrics.prometheus.enabled=true",
	}

	if err := runHelmCommand(ctx, args...); err != nil {
		return stacktrace.Errorf("failed to install traefik: %w", err)
	}

	return waitForDeployment(ctx, log, configPath, configContext, ingressNamespace, ingressControllerName, "traefik ingress controller")
}

// isIngressControllerRunning checks if the traefik ingress controller is already running.
func isIngressControllerRunning(ctx context.Context, log logging.Logger, configPath string, configContext string) (bool, error) {
	clientset, err := GetClientset(log, configPath, configContext)
	if err != nil {
		return false, stacktrace.Wrap(err)
	}

	// TODO(marun) Handle the case of the deployment being in a failed state
	_, err = clientset.AppsV1().Deployments(ingressNamespace).Get(ctx, ingressControllerName, metav1.GetOptions{})
	isRunning := !apierrors.IsNotFound(err) || err == nil
	return isRunning, nil
}

// runHelmCommand runs a Helm command with the given arguments.
func runHelmCommand(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "helm", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// createDefaultsConfigMap creates a ConfigMap containing defaults for the tmpnet namespace.
func createDefaultsConfigMap(ctx context.Context, log logging.Logger, configPath string, configContext string, namespace string) error {
	clientset, err := GetClientset(log, configPath, configContext)
	if err != nil {
		return stacktrace.Errorf("failed to get clientset: %w", err)
	}

	configMapName := defaultsConfigMapName

	// Check if configmap already exists
	_, err = clientset.CoreV1().ConfigMaps(namespace).Get(ctx, configMapName, metav1.GetOptions{})
	if err == nil {
		log.Info("defaults ConfigMap already exists",
			zap.String("namespace", namespace),
			zap.String("configMap", configMapName),
		)
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return stacktrace.Errorf("failed to check for configmap %s/%s: %w", namespace, configMapName, err)
	}

	log.Info("creating defaults ConfigMap",
		zap.String("namespace", namespace),
		zap.String("configMap", configMapName),
	)

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      configMapName,
			Namespace: namespace,
		},
		Data: map[string]string{
			ingressHostKey: fmt.Sprintf("localhost:%d", ingressNodePort),
		},
	}

	_, err = clientset.CoreV1().ConfigMaps(namespace).Create(ctx, configMap, metav1.CreateOptions{})
	if err != nil {
		return stacktrace.Errorf("failed to create configmap %s/%s: %w", namespace, configMapName, err)
	}

	return nil
}

// deployChaosMesh deploys Chaos Mesh using Helm.
func deployChaosMesh(ctx context.Context, log logging.Logger, configPath string, configContext string) error {
	log.Info("checking if chaos mesh is already running")

	isRunning, err := isChaosMeshRunning(ctx, log, configPath, configContext)
	if err != nil {
		return stacktrace.Errorf("failed to check chaos mesh status: %w", err)
	}
	if isRunning {
		log.Info("chaos mesh already running")
		return ensureChaosDaemonIPTables(ctx, log, configPath, configContext)
	}

	log.Info("deploying chaos mesh using Helm")

	// Add the helm repo for chaos-mesh
	if err := runHelmCommand(ctx, "repo", "add", "chaos-mesh", chaosMeshChartRepo); err != nil {
		return stacktrace.Errorf("failed to add chaos mesh helm repo: %w", err)
	}
	if err := runHelmCommand(ctx, "repo", "update"); err != nil {
		return stacktrace.Errorf("failed to update helm repos: %w", err)
	}

	// Install Chaos Mesh with all required settings including ingress
	args := []string{
		"install",
		chaosMeshReleaseName,
		chaosMeshChartName,
		"--namespace", chaosMeshNamespace,
		"--create-namespace",
		"--version", chaosMeshChartVersion,
		"--wait",
		"--set", "chaosDaemon.runtime=containerd",
		"--set", "chaosDaemon.socketPath=/run/containerd/containerd.sock",
		"--set", "dashboard.persistentVolume.enabled=true",
		"--set", "dashboard.persistentVolume.storageClass=standard",
		"--set", "dashboard.securityMode=false",
		"--set", "controllerManager.leaderElection.enabled=false",
		"--set", "dashboard.ingress.enabled=true",
		"--set", "dashboard.ingress.ingressClassName=traefik",
		"--set", "dashboard.ingress.hosts[0].name=" + chaosMeshDashboardHost,
	}

	if err := runHelmCommand(ctx, args...); err != nil {
		return stacktrace.Errorf("failed to install chaos mesh: %w", err)
	}

	// Wait for Chaos Mesh to be ready
	if err := waitForChaosMesh(ctx, log, configPath, configContext); err != nil {
		return stacktrace.Errorf("chaos mesh deployment failed: %w", err)
	}

	if err := ensureChaosDaemonIPTables(ctx, log, configPath, configContext); err != nil {
		return err
	}

	// Log access information
	log.Info("Chaos Mesh installed successfully",
		zap.String("dashboardURL", fmt.Sprintf("http://%s:%d", chaosMeshDashboardHost, ingressNodePort)),
	)
	log.Warn("Chaos Mesh dashboard security is disabled - use only for local development")

	return nil
}

// configureChaosDaemonIPTables wraps the chart's daemon command without
// changing its arguments. It returns false if the wrapper is already present.
func configureChaosDaemonIPTables(container *corev1.Container) bool {
	command := []string{"/bin/sh", "-c", chaosDaemonIPTablesScript, "chaos-daemon"}
	if slices.Equal(container.Command, command) {
		return false
	}
	container.Args = append(slices.Clone(container.Command), container.Args...)
	container.Command = command
	return true
}

func ensureChaosDaemonIPTables(ctx context.Context, log logging.Logger, configPath, configContext string) error {
	client, err := GetClientset(log, configPath, configContext)
	if err != nil {
		return stacktrace.Wrap(err)
	}
	daemons := client.AppsV1().DaemonSets(chaosMeshNamespace)
	daemon, err := daemons.Get(ctx, "chaos-daemon", metav1.GetOptions{})
	if err != nil {
		return stacktrace.Errorf("getting chaos daemon: %w", err)
	}
	found := false
	for i := range daemon.Spec.Template.Spec.Containers {
		container := &daemon.Spec.Template.Spec.Containers[i]
		if container.Name != "chaos-daemon" {
			continue
		}
		found = true
		if len(container.Command) == 0 {
			return stacktrace.New("chaos daemon has no explicit command")
		}
		if configureChaosDaemonIPTables(container) {
			daemon, err = daemons.Update(ctx, daemon, metav1.UpdateOptions{})
			if err != nil {
				return stacktrace.Errorf("configuring chaos daemon iptables: %w", err)
			}
		}
		break
	}
	if !found {
		return stacktrace.New("chaos daemon container not found")
	}
	generation := daemon.Generation
	return stacktrace.Wrap(wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		current, err := daemons.Get(ctx, "chaos-daemon", metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		status := current.Status
		return status.ObservedGeneration >= generation && status.DesiredNumberScheduled > 0 &&
			status.UpdatedNumberScheduled == status.DesiredNumberScheduled &&
			status.NumberReady == status.DesiredNumberScheduled, nil
	}))
}

// isChaosMeshRunning checks if Chaos Mesh is already running.
func isChaosMeshRunning(ctx context.Context, log logging.Logger, configPath string, configContext string) (bool, error) {
	clientset, err := GetClientset(log, configPath, configContext)
	if err != nil {
		return false, stacktrace.Wrap(err)
	}

	// Check if controller manager deployment exists
	_, err = clientset.AppsV1().Deployments(chaosMeshNamespace).Get(ctx, chaosMeshControllerName, metav1.GetOptions{})
	return !apierrors.IsNotFound(err), nil
}

// waitForChaosMesh waits for Chaos Mesh components to be ready.
func waitForChaosMesh(ctx context.Context, log logging.Logger, configPath string, configContext string) error {
	// Wait for controller manager
	if err := waitForDeployment(ctx, log, configPath, configContext, chaosMeshNamespace, chaosMeshControllerName, "chaos mesh controller manager"); err != nil {
		return stacktrace.Errorf("controller manager not ready: %w", err)
	}

	// Wait for dashboard
	return waitForDeployment(ctx, log, configPath, configContext, chaosMeshNamespace, chaosMeshDashboardName, "chaos mesh dashboard")
}

// waitForDeployment waits for a deployment to have at least one ready replica.
func waitForDeployment(ctx context.Context, log logging.Logger, configPath string, configContext string, namespace string, deploymentName string, displayName string) error {
	clientset, err := GetClientset(log, configPath, configContext)
	if err != nil {
		return stacktrace.Errorf("failed to get clientset: %w", err)
	}

	log.Info("waiting for " + displayName + " to be ready")
	err = wait.PollUntilContextCancel(ctx, statusCheckInterval, true /* immediate */, func(ctx context.Context) (bool, error) {
		deployment, err := clientset.AppsV1().Deployments(namespace).Get(ctx, deploymentName, metav1.GetOptions{})
		if err != nil {
			log.Debug("failed to get "+displayName+" deployment",
				zap.String("namespace", namespace),
				zap.String("deployment", deploymentName),
				zap.Error(err),
			)
			return false, nil
		}
		if deployment.Status.ReadyReplicas == 0 {
			log.Debug("waiting for "+displayName+" to become ready",
				zap.String("namespace", namespace),
				zap.String("deployment", deploymentName),
				zap.Int32("readyReplicas", deployment.Status.ReadyReplicas),
				zap.Int32("replicas", deployment.Status.Replicas),
			)
			return false, nil
		}

		log.Info(displayName+" is ready",
			zap.String("namespace", namespace),
			zap.String("deployment", deploymentName),
			zap.Int32("readyReplicas", deployment.Status.ReadyReplicas),
		)
		return true, nil
	})
	if err != nil {
		return stacktrace.Errorf("%s not ready before timeout: %w", displayName, err)
	}
	return nil
}
