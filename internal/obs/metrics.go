// Package obs exposes the server's health to Prometheus. The counters are
// read from the hub when scraped, so /metrics and what players see are the
// same numbers.
package obs

import (
	"net/http"
	"net/http/pprof"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/JavierPoduje/battlesship/internal/hub"
)

// Metrics returns the /metrics handler for a hub.
func Metrics(h *hub.Hub) http.Handler {
	r := prometheus.NewRegistry()
	r.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), hubCollector{h})
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(r, promhttp.HandlerOpts{}))
	// Profiles share the private port: `fly proxy 9091` then go tool pprof.
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	return mux
}

var (
	onlineDesc   = prometheus.NewDesc("battlesship_online", "Connected players (bots never count).", []string{"client"}, nil)
	atSeaDesc    = prometheus.NewDesc("battlesship_at_sea", "Live matches between players.", nil, nil)
	queueDesc    = prometheus.NewDesc("battlesship_queue", "Players waiting for a match.", nil, nil)
	finishedDesc = prometheus.NewDesc("battlesship_matches_finished_total", "Matches finished since start.", []string{"reason"}, nil)
)

type hubCollector struct{ h *hub.Hub }

func (c hubCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- onlineDesc
	ch <- atSeaDesc
	ch <- queueDesc
	ch <- finishedDesc
}

func (c hubCollector) Collect(ch chan<- prometheus.Metric) {
	p := c.h.Presence()
	ch <- prometheus.MustNewConstMetric(onlineDesc, prometheus.GaugeValue, float64(p.Terminal), "ssh")
	ch <- prometheus.MustNewConstMetric(onlineDesc, prometheus.GaugeValue, float64(p.Web), "web")
	ch <- prometheus.MustNewConstMetric(atSeaDesc, prometheus.GaugeValue, float64(p.AtSea))
	ch <- prometheus.MustNewConstMetric(queueDesc, prometheus.GaugeValue, float64(p.Queue))
	for reason, n := range c.h.Finished() {
		ch <- prometheus.MustNewConstMetric(finishedDesc, prometheus.CounterValue, float64(n), reason)
	}
}
