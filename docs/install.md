# Install

Install with Helm:

```sh
helm upgrade --install hetzner-operator oci://ghcr.io/bakseter/charts/hetzner-operator \
  --version 0.1.1 \
  --namespace hetzner-operator-system \
  --create-namespace
```

Check the operator:

```sh
kubectl -n hetzner-operator-system get pods
kubectl -n hetzner-operator-system logs deployment/hetzner-operator
```

Continue with [bucket setup](buckets.md).
