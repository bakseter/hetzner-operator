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

Hetzner credentials normally can access every bucket in their project. Use a separate project or the optional `accessControl` field for isolation.

## Create a bucket

Edit `examples/bucket.yaml`: replace `change-me-unique-bucket` with a globally unique name and select a location. Then run:

```sh
kubectl apply -f examples/bucket.yaml
kubectl -n default get bucket example -w
```

The bucket is ready when `READY` is `True`. Errors are reported in its `Ready` condition.

Names and locations are immutable. The operator checks the bucket every five minutes and recreates it if it disappears.

### Optional access control

By default, every S3 access key in the bucket's project can access the bucket. To restrict it to selected keys, uncomment `accessControl` in `examples/bucket.yaml` and replace all placeholders:

- `projectID` is the numeric ID of the Hetzner project containing the bucket, operator credentials, and allowed credentials. Do not include the `p` prefix.
- `allowedAccessKeys` lists the access key IDs that should retain access. The operator's own access key is always included.

The bucket, operator credentials, and every allowed credential must be in the same project; this mode does not configure cross-project access. The operator owns the bucket's entire policy: enabling access control replaces any existing policy, and removing `accessControl` deletes it. Do not manage the policy separately. After applying a policy, Hetzner Console may no longer be able to list the bucket's objects.

The operator's current access key must already be allowed by the remote policy. If you rotate that key or change `projectID`, the new credentials may be denied before the operator can update the policy. Update the remote policy with another authorized credential first, then reconcile the Bucket again.

## Delete a bucket

`deletionPolicy: Retain` is the default: deleting the custom resource leaves the remote bucket and its objects untouched.

With `deletionPolicy: Delete`, the operator also deletes the remote bucket. It never deletes objects; Hetzner rejects deletion of a non-empty bucket, so empty it first or change the policy back to `Retain`.

See [CloudNativePG](examples.md) for an optional backup example.
