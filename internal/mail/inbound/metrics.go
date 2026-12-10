package inbound

import "github.com/prometheus/client_golang/prometheus"

// Metrics are the inbound mail counters.
type Metrics struct {
	// Messages counts messages by source (smtp, ses, resend) and result:
	// accepted, rejected (unknown recipient), deferred (temporary failure),
	// delivered and junk (filed, per mailbox).
	Messages *prometheus.CounterVec
	// Latency is the time from acceptance to being filed.
	Latency *prometheus.HistogramVec
	// Webhooks counts relay webhook requests by provider kind and result.
	Webhooks *prometheus.CounterVec
}

// NewMetrics registers the metrics on reg.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Messages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_inbound_messages_total",
			Help: "Inbound messages by source and result (accepted, rejected, deferred, delivered, junk).",
		}, []string{"source", "result"}),
		Latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "mailsail_inbound_filing_seconds",
			Help:    "Time from accepting a message to filing it in mailboxes.",
			Buckets: []float64{.05, .1, .25, .5, 1, 2, 5, 10, 30, 60, 300},
		}, []string{"source"}),
		Webhooks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "mailsail_relay_webhooks_total",
			Help: "Relay inbound webhook requests by provider kind and result (ok, unauthorized, invalid, error).",
		}, []string{"kind", "result"}),
	}
	reg.MustRegister(m.Messages, m.Latency, m.Webhooks)
	return m
}
