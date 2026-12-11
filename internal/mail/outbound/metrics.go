package outbound

import "github.com/prometheus/client_golang/prometheus"

// Metrics are the sending metrics.
type Metrics struct {
	Submitted   *prometheus.CounterVec
	Sent        *prometheus.CounterVec
	RelayErrors *prometheus.CounterVec
	SendLatency *prometheus.HistogramVec
	Events      *prometheus.CounterVec
	Paused      *prometheus.CounterVec
}

// NewMetrics registers the sending metrics.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Paused: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_sending_paused_total",
			Help: "Workspaces whose sending was paused automatically, by reason (bounce_rate, complaint_rate). Alert on any increase.",
		}, []string{"reason"}),
		Submitted: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_outbound_submitted_total",
			Help: "Messages submitted for sending, by result (queued, over_limit).",
		}, []string{"result"}),
		Sent: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_outbound_messages_total",
			Help: "Messages handed to a relay (sent) or given up (failed), by relay kind.",
		}, []string{"relay", "result"}),
		RelayErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_relay_errors_total",
			Help: "Failed send attempts, by relay kind and whether the failure was temporary or permanent.",
		}, []string{"relay", "kind"}),
		SendLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "mailsail_relay_send_seconds",
			Help:    "Time a relay took to accept (or refuse) a message.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60},
		}, []string{"relay"}),
		Events: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_delivery_events_total",
			Help: "Delivery events reported by relays, by type.",
		}, []string{"type"}),
	}
	reg.MustRegister(m.Submitted, m.Sent, m.RelayErrors, m.SendLatency, m.Events)
	return m
}
