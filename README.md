# VSCode Operator

The VSCode Operator manages code-server workloads from the namespaced
`web.imau.cc/v1` `VSCode` custom resource. It reconciles a Deployment, Service,
ConfigMap, and ServiceAccount. It can also manage a PersistentVolumeClaim and an
Ingress when configured.

## Install

Build and push the controller image to a registry accessible by the cluster:

```sh
make docker-build docker-push IMG=<registry>/vscode-operator:<tag>
```

Install the CRD and deploy the controller:

```sh
make install
make deploy IMG=<registry>/vscode-operator:<tag>
```

The deploying identity needs permission to install CRDs and cluster-scoped RBAC
resources.

## Create a VSCode instance

The example resource is in the `dev` namespace:

```sh
kubectl create namespace dev
kubectl apply -k config/samples/
```

Example:

```yaml
apiVersion: web.imau.cc/v1
kind: VSCode
metadata:
  name: vscode-sample
  namespace: dev
spec:
  image: docker.io/serialt/vscode:latest
  port: 80
  svcPort: 80
  config:
  domain: vscode.example.com
  persistence:
    enabled: true
    size: 2Gi
    mountPath: /data
```

`replicas` is limited to 0 or 1 and defaults to 1. `image`, `port`, and
`svcPort` default to `docker.io/serialt/vscode:latest` and port 80. `password`
defaults to `code`; the controller hashes it with Argon2i before placing it in
the ConfigMap. An explicit `config.HASHED_PASSWORD` takes precedence.
`nameOverride` optionally overrides the container name; when omitted, it is
`vscode`, matching the chart's default name.
`spec.password` is still stored in the custom resource, so protect access to
that resource and use a stronger value outside trusted environments.
Other `config` entries are also exposed through the ConfigMap.
Setting `domain` creates an Ingress for `/`; `ingress.enabled: false` disables
it, while `ingress.hosts` can configure multiple hosts and paths. The optional
`persistence` block creates and mounts a PVC. Pod scheduling, security context,
probes, resources, pull secrets, and ServiceAccount settings can also be set
using the corresponding `spec` fields.
If `ingressClassName` is omitted, the Ingress leaves its class unset so the
cluster's default IngressClass can handle it.

The operator does not manage Helm's autoscaling or Istio VirtualService
features.

Check the custom resource and managed objects:

```sh
kubectl get vscodes -n dev
kubectl get deployments,services,configmaps,serviceaccounts,persistentvolumeclaims,ingresses -n dev
```

## Development

Regenerate the CRD and RBAC manifests after changing API definitions:

```sh
make manifests
make generate
```

Run the unit tests with:

```sh
make test
```

Remove the sample resource and uninstall the controller and CRD:

```sh
kubectl delete -k config/samples/
make undeploy
make uninstall
kubectl delete namespace dev
```

## License

Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License"); you may not use
this file except in compliance with the License. You may obtain a copy of the
License at <http://www.apache.org/licenses/LICENSE-2.0>.
