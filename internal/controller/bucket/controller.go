package bucket

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	objectstoragev1alpha1 "github.com/bakseter/hetzner-operator/api/v1alpha1"
	"github.com/bakseter/hetzner-operator/internal/environment"
)

const bucketFinalizer = "objectstorage.hetzner.bakseter.no/bucket"

var projectIDPattern = regexp.MustCompile(`^[0-9]+$`)

type BucketReconciler struct {
	client.Client
	APIReader   client.Reader
	NewS3Client func(endpoint, location string, creds S3Credentials) (S3Client, error)
	Environment *environment.Environment
	Now         func() time.Time
}

// +kubebuilder:rbac:groups=objectstorage.hetzner.bakseter.no,resources=buckets,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=objectstorage.hetzner.bakseter.no,resources=buckets/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=objectstorage.hetzner.bakseter.no,resources=buckets/finalizers,verbs=update

func (r *BucketReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	bucket := &objectstoragev1alpha1.Bucket{}

	if err := r.Get(ctx, req.NamespacedName, bucket); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !bucket.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, bucket)
	}

	if !controllerutil.ContainsFinalizer(bucket, bucketFinalizer) {
		controllerutil.AddFinalizer(bucket, bucketFinalizer)
		if err := r.Update(ctx, bucket); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{Requeue: true}, nil
	}

	if err := validateAccessControl(bucket.Spec.AccessControl); err != nil {
		return r.fail(ctx, bucket, "InvalidAccessControl", err)
	}

	s3Client, err := r.s3Client(ctx, bucket)
	if err != nil {
		return r.fail(ctx, bucket, "CredentialsError", err)
	}

	exists, actualLocation, err := s3Client.bucketExists(ctx, bucket.Spec.Name, bucket.Spec.Location)
	if err != nil {
		return r.fail(ctx, bucket, "S3Error", fmt.Errorf("check bucket: %w", err))
	}

	if exists && actualLocation != bucket.Spec.Location {
		return r.fail(ctx, bucket, "LocationMismatch", fmt.Errorf("bucket %q exists in location %q, not %q", bucket.Spec.Name, actualLocation, bucket.Spec.Location))
	}

	if !exists {
		logger.Info("Creating bucket", "bucket", bucket.Spec.Name, "location", bucket.Spec.Location)

		if err := s3Client.createBucket(ctx, bucket.Spec.Name, bucket.Spec.Location); err != nil {
			return r.fail(ctx, bucket, "CreateFailed", fmt.Errorf("create bucket: %w", err))
		}
	}

	actualPolicy, err := s3Client.getBucketPolicy(ctx, bucket.Spec.Name)
	if err != nil {
		return r.fail(ctx, bucket, "GetPolicyFailed", fmt.Errorf("get bucket policy: %w", err))
	}

	if bucket.Spec.AccessControl == nil {
		if actualPolicy != nil {
			logger.Info("Removing bucket policy", "bucket", bucket.Spec.Name)
			if err := s3Client.setBucketPolicy(ctx, bucket.Spec.Name, BucketPolicy{}); err != nil {
				return r.fail(ctx, bucket, "DeletePolicyFailed", fmt.Errorf("delete bucket policy: %w", err))
			}
		}
	} else {
		policy := newBucketPolicy(
			bucket.Spec.Name,
			bucket.Spec.AccessControl.ProjectID,
			r.Environment.S3AccessKey,
			bucket.Spec.AccessControl.AllowedAccessKeys,
		)
		if !policiesEqual(actualPolicy, policy) {
			logger.Info("Setting bucket policy", "bucket", bucket.Spec.Name)
			if err := s3Client.setBucketPolicy(ctx, bucket.Spec.Name, *policy); err != nil {
				return r.fail(ctx, bucket, "SetPolicyFailed", fmt.Errorf("set bucket policy: %w", err))
			}
		}
	}

	statusPatch := client.MergeFrom(bucket.DeepCopy())

	bucket.Status.Ready = true
	bucket.Status.Endpoint = fmt.Sprintf("https://%s.your-objectstorage.com", bucket.Spec.Location)
	bucket.Status.ObservedGeneration = bucket.Generation

	meta.SetStatusCondition(&bucket.Status.Conditions, metav1.Condition{
		Type:               "Ready",
		Status:             metav1.ConditionTrue,
		ObservedGeneration: bucket.Generation,
		Reason:             "Reconciled",
		Message:            "Bucket exists",
		LastTransitionTime: metav1.NewTime(r.now()),
	})
	if err := r.Status().Patch(ctx, bucket, statusPatch); err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{RequeueAfter: 5 * time.Minute}, nil
}

func validateAccessControl(accessControl *objectstoragev1alpha1.AccessControl) error {
	if accessControl == nil {
		return nil
	}
	if !projectIDPattern.MatchString(accessControl.ProjectID) {
		return errors.New("spec.accessControl.projectID must contain only digits")
	}
	for _, accessKey := range accessControl.AllowedAccessKeys {
		if strings.TrimSpace(accessKey) == "" {
			return errors.New("spec.accessControl.allowedAccessKeys must not contain blank values")
		}
		if accessKey != strings.TrimSpace(accessKey) {
			return errors.New("spec.accessControl.allowedAccessKeys must not contain leading or trailing whitespace")
		}
	}
	return nil
}

func (r *BucketReconciler) reconcileDelete(ctx context.Context, bucket *objectstoragev1alpha1.Bucket) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(bucket, bucketFinalizer) {
		return ctrl.Result{}, nil
	}

	if bucket.Spec.DeletionPolicy != objectstoragev1alpha1.DeletionPolicyDelete {
		controllerutil.RemoveFinalizer(bucket, bucketFinalizer)
		return ctrl.Result{}, r.Update(ctx, bucket)
	}

	s3Client, err := r.s3Client(ctx, bucket)
	if err != nil {
		return ctrl.Result{}, err
	}

	if err := s3Client.deleteBucket(ctx, bucket.Spec.Name, bucket.Spec.Location); err != nil {
		log.FromContext(ctx).Error(err, "Bucket deletion failed; empty the bucket manually before retrying", "bucket", bucket.Spec.Name)
		return ctrl.Result{}, err
	}

	controllerutil.RemoveFinalizer(bucket, bucketFinalizer)

	return ctrl.Result{}, r.Update(ctx, bucket)
}

func (r *BucketReconciler) s3Client(_ context.Context, bucket *objectstoragev1alpha1.Bucket) (S3Client, error) {
	endpoint := bucket.Spec.Location + ".your-objectstorage.com"

	newClient := r.NewS3Client
	if newClient == nil {
		newClient = func(endpoint, location string, creds S3Credentials) (S3Client, error) {
			return NewS3Client(endpoint, location, creds)
		}
	}

	return newClient(
		endpoint,
		bucket.Spec.Location,
		S3Credentials{
			AccessKey: r.Environment.S3AccessKey,
			SecretKey: r.Environment.S3SecretKey,
		},
	)
}

func (r *BucketReconciler) fail(ctx context.Context, bucket *objectstoragev1alpha1.Bucket, reason string, cause error) (ctrl.Result, error) {
	statusPatch := client.MergeFrom(bucket.DeepCopy())

	bucket.Status.Ready = false
	bucket.Status.Endpoint = ""
	bucket.Status.ObservedGeneration = bucket.Generation

	meta.SetStatusCondition(&bucket.Status.Conditions, metav1.Condition{
		Type:               "Ready",
		Status:             metav1.ConditionFalse,
		ObservedGeneration: bucket.Generation,
		Reason:             reason,
		Message:            cause.Error(),
		LastTransitionTime: metav1.NewTime(r.now()),
	})
	if err := r.Status().Patch(ctx, bucket, statusPatch); err != nil {
		return ctrl.Result{}, errors.Join(cause, err)
	}

	return ctrl.Result{}, cause
}

func (r *BucketReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}

	return time.Now()
}

func (r *BucketReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&objectstoragev1alpha1.Bucket{}).
		Complete(r)
}
