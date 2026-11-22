package metrics

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/dusan/wasched/backend/internal/db/sqlc"
)

// StatusSource reports in-memory WhatsApp account counts keyed by wa_status.
type StatusSource interface{ StatusCounts() map[string]int }

var descWAAccounts = prometheus.NewDesc("wasched_wa_accounts",
	"WhatsApp accounts by status.", []string{"status"}, nil)

type waCollector struct{ src StatusSource }

func (waCollector) Describe(ch chan<- *prometheus.Desc) { ch <- descWAAccounts }

func (c waCollector) Collect(ch chan<- prometheus.Metric) {
	counts := c.src.StatusCounts()
	for _, s := range sqlc.AllWaStatusValues() {
		ch <- prometheus.MustNewConstMetric(descWAAccounts, prometheus.GaugeValue, float64(counts[string(s)]), string(s))
	}
}

// RegisterWACollector registers wasched_wa_accounts{status} backed by src.
func (m *Metrics) RegisterWACollector(src StatusSource) {
	m.Reg.MustRegister(waCollector{src: src})
}
