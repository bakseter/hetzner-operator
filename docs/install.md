# Install

Install with Helm:

```sh
helm upgrade --install hetzner-operator ./charts/hetzner-operator \
  --namespace hetzner-operator \
  --create-namespace
```

The default image is `ghcr.io/bakseter/hetzner-operator/hetzner-operator:latest`. Select another tag with `--set image.tag=<tag>`.

Check the operator:

```sh
kubectl -n hetzner-operator get pods
kubectl -n hetzner-operator logs deployment/hetzner-operator
```

To use a local image, build it and set `image.tag`:

```sh
docker build -t ghcr.io/bakseter/hetzner-operator/hetzner-operator:dev .
helm upgrade --install hetzner-operator ./charts/hetzner-operator \
  --namespace hetzner-operator \
  --create-namespace \
  --set image.tag=dev
```

Load the image into your local cluster first if needed. Continue with [bucket setup](buckets.md).
