package controller

import (
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/KlebersonDuarte/Sternway/api/v1alpha1"
)

var checkStarted = prometheus.NewDesc("sternway_release_check_started_seconds",
	"When the check of a version started.", []string{"app", "namespace", "version", "digest", "check", "verdict", "reason", "returned_to"}, nil)

type Metrics struct {
	Reader     client.Reader
	Namespaces []string
}

func (m *Metrics) Describe(descriptions chan<- *prometheus.Desc) { descriptions <- checkStarted }

func (m *Metrics) Collect(metrics chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, namespace := range m.Namespaces {
		var checks v1alpha1.ReleaseCheckList
		if err := m.Reader.List(ctx, &checks, client.InNamespace(namespace)); err != nil {
			log.Log.Error(err, "the checks were not read", "namespace", namespace)
			continue
		}
		for _, check := range checks.Items {
			if check.Status.Verdict == "" {
				continue
			}
			returnedTo := ""
			if check.Status.Verdict == returnedVerdict {
				returnedTo = check.Status.Rollback.Version
			}
			metrics <- prometheus.MustNewConstMetric(checkStarted, prometheus.GaugeValue, float64(check.Spec.StartedAt.Unix()),
				check.Spec.Deployment, check.Namespace, check.Spec.Version, check.Spec.Digest, check.Name, string(check.Status.Verdict), check.Status.Reason, returnedTo)
		}
	}
}
