# Manage buckets

## Credentials

Generate S3 credentials in Hetzner Console under **Security → S3 Credentials**.
Use the same project for the credentials and bucket.

Create a Secret in the bucket's namespace:

```sh
kubectl -n default create secret generic hetzner-s3 \
  --from-literal=ACCESS_KEY_ID='<access-key>' \
  --from-literal=ACCESS_SECRET_KEY='<secret-key>'
```

Hetzner credentials normally can access every bucket in their project. Use a separate project or bucket policy for isolation.

## Create a bucket

Edit `examples/bucket.yaml`: replace `change-me-unique-bucket` with a globally unique name and select a location. Then run:

```sh
kubectl apply -f examples/bucket.yaml
kubectl -n default get bucket example -w
```

The bucket is ready when `READY` is `True`. Errors are reported in its `Ready` condition.

Names and locations are immutable. The operator checks the bucket every five minutes and recreates it if it disappears.

## Delete a bucket

`deletionPolicy: Retain` is the default: deleting the custom resource leaves the remote bucket and its objects untouched.

With `deletionPolicy: Delete`, the operator also deletes the remote bucket. It never deletes objects; Hetzner rejects deletion of a non-empty bucket, so empty it first or change the policy back to `Retain`.

See [CloudNativePG](examples.md) for an optional backup example.
