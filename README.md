# Hetzner operator

A Kubernetes operator for Hetzner cloud resources.

It currently manages S3 Object Storage buckets only; more resources might be supported in the future.

- Create and delete private buckets`.
- Reconcile buckets every five minutes.
- Keep remote buckets by default, or delete them with `deletionPolicy: Delete`.

Since Hetzner has no public API for managing S3 credentials,
they must be created and revoked in the Hetzner Console and put into a `Secret`.

## Documentation

- [Install](docs/install.md)
- [Manage buckets](docs/buckets.md)
- [CloudNativePG example](docs/examples.md)

## Development

```sh
make manifests
make test
make build
```

Container images are published to `ghcr.io/bakseter/hetzner-operator/hetzner-operator` by `.github/workflows/build.yaml`.
