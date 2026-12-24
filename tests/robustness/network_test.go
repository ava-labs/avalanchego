// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

//go:build robustness

package robustness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"
)

var networkChaosResource = schema.GroupVersionResource{
	Group: "chaos-mesh.org", Version: "v1alpha1", Resource: "networkchaos",
}

func TestNetworkPartition(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{CurrentContext: "kind-kind"},
	).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	namespace, err := client.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{GenerateName: "chaos-mesh-check-"},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	name := namespace.Name
	chaos := dynamicClient.Resource(networkChaosResource).Namespace(name)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		if err := chaos.Delete(cleanupCtx, "partition", metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete experiment: %v", err)
		}
		if err := client.CoreV1().Namespaces().Delete(cleanupCtx, name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			t.Errorf("delete namespace: %v", err)
		}
	})

	for _, podName := range []string{"source", "target"} {
		_, err := client.CoreV1().Pods(name).Create(ctx, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: podName, Labels: map[string]string{"chaos-check": podName}},
			Spec: corev1.PodSpec{
				RestartPolicy: corev1.RestartPolicyNever,
				Containers: []corev1.Container{{
					Name: "busybox", Image: "busybox:latest", ImagePullPolicy: corev1.PullIfNotPresent,
					Command: []string{"sleep", "600"},
				}},
			},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
	}
	var targetIP string
	err = wait.PollUntilContextTimeout(ctx, time.Second, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		for _, podName := range []string{"source", "target"} {
			pod, err := client.CoreV1().Pods(name).Get(ctx, podName, metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			ready := false
			for _, condition := range pod.Status.Conditions {
				if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
					ready = true
				}
			}
			if !ready || pod.Status.PodIP == "" {
				return false, nil
			}
			if podName == "target" {
				targetIP = pod.Status.PodIP
			}
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("wait for test pods: %v", err)
	}
	if output, err := ping(ctx, client, config, name, targetIP); err != nil {
		t.Fatalf("ping before partition: %v\n%s", err, output)
	}

	selector := func(pod string) map[string]any {
		return map[string]any{"namespaces": []any{name}, "labelSelectors": map[string]any{"chaos-check": pod}}
	}
	_, err = chaos.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "chaos-mesh.org/v1alpha1", "kind": "NetworkChaos",
		"metadata": map[string]any{"name": "partition", "namespace": name},
		"spec": map[string]any{
			"action": "partition", "mode": "all", "selector": selector("source"), "direction": "to",
			"target": map[string]any{"mode": "all", "selector": selector("target")},
		},
	}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	err = wait.PollUntilContextTimeout(ctx, time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		object, err := chaos.Get(ctx, "partition", metav1.GetOptions{})
		if err != nil {
			return false, err
		}
		conditions, _, err := unstructured.NestedSlice(object.Object, "status", "conditions")
		if err != nil {
			return false, err
		}
		for _, item := range conditions {
			condition, ok := item.(map[string]any)
			if ok && condition["type"] == "AllInjected" && condition["status"] == "True" {
				return true, nil
			}
		}
		return false, nil
	})
	if err != nil {
		object, getErr := chaos.Get(ctx, "partition", metav1.GetOptions{})
		if getErr == nil {
			t.Logf("experiment status: %v", object.Object["status"])
		}
		t.Fatalf("wait for partition: %v", err)
	}
	output, err := ping(ctx, client, config, name, targetIP)
	var exitErr utilexec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitStatus() != 1 {
		t.Fatalf("expected ping to fail during partition, got %v\n%s", err, output)
	}

	if err := chaos.Delete(ctx, "partition", metav1.DeleteOptions{}); err != nil {
		t.Fatalf("delete partition: %v", err)
	}
	err = wait.PollUntilContextTimeout(ctx, time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		_, err := chaos.Get(ctx, "partition", metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, err
	})
	if err != nil {
		t.Fatalf("wait for partition removal: %v", err)
	}
	err = wait.PollUntilContextTimeout(ctx, 2*time.Second, 60*time.Second, true, func(ctx context.Context) (bool, error) {
		_, err := ping(ctx, client, config, name, targetIP)
		return err == nil, nil
	})
	if err != nil {
		t.Fatalf("connectivity did not recover: %v", err)
	}
}

func ping(ctx context.Context, client kubernetes.Interface, config *rest.Config, namespace, targetIP string) (string, error) {
	req := client.CoreV1().RESTClient().Post().Resource("pods").Namespace(namespace).Name("source").SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: "busybox", Command: []string{"ping", "-c", "3", "-W", "2", targetIP}, Stdout: true, Stderr: true,
		}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(config, "POST", req.URL())
	if err != nil {
		return "", fmt.Errorf("create pod exec: %w", err)
	}
	var stdout, stderr bytes.Buffer
	err = executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdout: &stdout, Stderr: &stderr})
	return stdout.String() + stderr.String(), err
}
