package controller

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/KlebersonDuarte/Sternway/api/v1alpha1"
	"github.com/KlebersonDuarte/Sternway/internal/evidence"
	"github.com/KlebersonDuarte/Sternway/internal/gitops"
)

type Config struct {
	Namespaces []string
	Prometheus string
	Git        string
	Repository string
	TokenFile  string
}

func Run(ctx context.Context, config Config, logger *slog.Logger) error {
	ctrl.SetLogger(logr.FromSlogHandler(logger.Handler()))
	if len(config.Namespaces) == 0 {
		return errors.New("at least one namespace is necessary")
	}
	source, err := evidence.NewPrometheus(config.Prometheus, 5*time.Second)
	if err != nil {
		return err
	}

	repository, err := gitops.NewGitea(config.Git, config.Repository, config.TokenFile, 10*time.Second)
	if err != nil {
		return err
	}

	scheme := runtime.NewScheme()
	if err := errors.Join(clientgoscheme.AddToScheme(scheme), v1alpha1.AddToScheme(scheme)); err != nil {
		return err
	}
	watched := map[string]cache.Config{}
	for _, namespace := range config.Namespaces {
		watched[namespace] = cache.Config{}
	}
	lease, renew, retry := 60*time.Second, 40*time.Second, 5*time.Second
	restConfig, err := ctrl.GetConfig()
	if err != nil {
		return err
	}
	manager, err := ctrl.NewManager(restConfig, ctrl.Options{
		Scheme:                        scheme,
		Cache:                         cache.Options{DefaultNamespaces: watched},
		Client:                        client.Options{Cache: &client.CacheOptions{DisableFor: []client.Object{&v1alpha1.ReleaseCheck{}, &corev1.Pod{}, &appsv1.StatefulSet{}}}},
		Metrics:                       metricsserver.Options{BindAddress: ":9100"},
		HealthProbeBindAddress:        ":8081",
		LeaderElection:                true,
		LeaderElectionID:              "sternway",
		LeaderElectionReleaseOnCancel: true,
		LeaseDuration:                 &lease,
		RenewDeadline:                 &renew,
		RetryPeriod:                   &retry,
	})
	if err != nil {
		return err
	}
	if err := (&Releases{Client: manager.GetClient(), Evidence: source, Git: repository, Now: time.Now}).SetupWithManager(manager); err != nil {
		return err
	}
	if err := metrics.Registry.Register(&Metrics{Reader: manager.GetAPIReader(), Namespaces: config.Namespaces}); err != nil {
		return err
	}
	if err := manager.AddHealthzCheck("alive", healthz.Ping); err != nil {
		return err
	}
	return manager.Start(ctx)
}
