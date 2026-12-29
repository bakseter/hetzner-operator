# CloudNativePG example

Real-world example that uses Hetzner Operator to configure buckets for CNPG Barman Cloud backups.

1. Create a bucket by following [Manage buckets](buckets.md).
2. Add the region used for S3 signing to the same Secret:

   ```sh
   kubectl -n default patch secret hetzner-s3 --type merge \
     -p '{"stringData":{"AWS_REGION":"fsn1"}}'
   ```

3. In `examples/cloudnativepg.yaml`, set the same bucket name and location as in `examples/bucket.yaml`. Apply it and wait for the cluster:

   ```sh
   kubectl apply -f examples/cloudnativepg.yaml
   kubectl -n default wait --for=condition=Ready cluster/pg --timeout=10m
   ```

4. Start one backup:

   ```sh
   kubectl apply -f examples/cloudnativepg-backup.yaml
   kubectl -n default get backup pg-initial -w
   ```

Verify that backup and WAL objects reach Hetzner, and test a restore. Use the Barman Cloud Plugin documentation for schedules and retention.
