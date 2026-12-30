package main

import (
	"flag"
	"os"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	objectstoragev1alpha1 "github.com/bakseter/hetzner-operator/api/v1alpha1"
	"github.com/bakseter/hetzner-operator/internal/controller/bucket"
	"github.com/bakseter/hetzner-operator/internal/environment"
)

func main() {
	var metricsAddr string
	var probeAddr string
	var enableLeaderElection bool

	flag.StringVar(&metricsAddr, "metrics-bind-address", ":8080", "Metrics endpoint address; use 0 to disable")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "Health probe endpoint address")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false, "Enable leader election")

	opts := zap.Options{Development: true}
	opts.BindFlags(flag.CommandLine)

	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	scheme := runtime.NewScheme()

	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(objectstoragev1alpha1.AddToScheme(scheme))

	env, err := environment.NewEnvironment()
	if err != nil {
		ctrl.Log.Error(err, "Unable to load environment variables")
		os.Exit(1)
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: metricsAddr},
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "hetzner-operator.objectstorage.hetzner.bakseter.no",
	})
	if err != nil {
		ctrl.Log.Error(err, "Unable to create manager")
		os.Exit(1)
	}

	if err := (&bucket.BucketReconciler{
		Client:      mgr.GetClient(),
		APIReader:   mgr.GetAPIReader(),
		Environment: env,
	}).SetupWithManager(mgr); err != nil {
		ctrl.Log.Error(err, "Unable to create bucket controller")
		os.Exit(1)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		ctrl.Log.Error(err, "Unable to add health check")
		os.Exit(1)
	}

	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		ctrl.Log.Error(err, "Unable to add ready check")
		os.Exit(1)
	}

	ctrl.Log.Info("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		ctrl.Log.Error(err, "Manager exited")
		os.Exit(1)
	}
}
