package components

import "github.com/prometheus/client_golang/prometheus"

var (
	JobsEnqueued = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "zolo_jobs_enqueued_total",
		Help: "Total sync jobs enqueued.",
	})
	JobsDispatched = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "zolo_jobs_dispatched_total",
		Help: "Total sync jobs successfully dispatched to ERP.",
	})
	JobsFailed = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "zolo_jobs_failed_total",
		Help: "Total failed job attempts (transient).",
	})
	JobsDeadLettered = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "zolo_jobs_dead_lettered_total",
		Help: "Total jobs moved to DEAD_LETTER.",
	})
	JobRetries = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "zolo_job_retries_total",
		Help: "Total retry attempts executed.",
	})
	QueueDepth = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "zolo_queue_depth",
		Help: "Current number of PENDING or FAILED jobs waiting to run.",
	})
	OldestPendingJobAge = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "zolo_oldest_pending_job_age_seconds",
		Help: "Age in seconds of the oldest PENDING job.",
	})
)

func InitMetrics() {
	prometheus.MustRegister(
		JobsEnqueued,
		JobsDispatched,
		JobsFailed,
		JobsDeadLettered,
		JobRetries,
		QueueDepth,
		OldestPendingJobAge,
	)
}
