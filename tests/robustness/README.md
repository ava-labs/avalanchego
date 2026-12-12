# Robustness tests

The robustness tests check fault injection in a local kind cluster. A ready
Chaos Mesh deployment alone does not show that it can affect network traffic.

## Table of contents

- [Run the tests](#run-the-tests)
- [Network partition check](#network-partition-check)

## Run the tests

Run the suite from the repository root:

```bash
task test-robustness
```

The task builds `tmpnetctl`, starts or reuses the kind cluster, and installs
Chaos Mesh if needed. It then runs the tests against the `kind-kind` kubeconfig
context. The test pods require access to the BusyBox image.

To run the Go tests against an already configured cluster:

```bash
go test -tags=robustness -count=1 -v ./tests/robustness
```

The build tag keeps these cluster-dependent tests out of ordinary Go test runs.

## Network partition check

The test creates two pods in a separate namespace. It checks that they can
communicate, that a Chaos Mesh partition blocks their traffic, and that
connectivity returns after the partition is removed. The test requests deletion
of its experiment and namespace on exit; it does not delete the cluster. If
Chaos Mesh cannot recover an experiment, its finalizers may delay cleanup.

This check covers an IPv4 partition, not every Chaos Mesh experiment or network
configuration. Keep the traffic and recovery checks when changing the test:
pod readiness or a successful Helm install cannot show that fault injection
works. For the daemon's backend configuration and its limits, see the
[tmpnet Chaos Mesh documentation](../fixture/tmpnet/README.md#chaos-mesh).
