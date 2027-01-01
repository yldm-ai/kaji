//go:build !js

package server

import (
	"net/http"
	"runtime"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// metricsPath serves the numbers of this daemon in the format of Prometheus, to whoever may read its status page.
//
// Note: what may be a label and who may read it, see .agents/notes/implemented/feature/2026-12-31-the-daemon-serves-metrics.md.
const metricsPath = "/metrics"

// Where a webhook that this daemon received was going.
const (
	webhookToAutomation = "automation" // a schedule or workflow
	webhookToBot        = "bot"
	webhookToGitHub     = "github" // the pull request events
)

var (
	runOutcomes   = []string{protocol.ScheduleRunCompleted, protocol.ScheduleRunFailed, protocol.ScheduleRunSkipped, protocol.ScheduleRunInterrupted}
	sessionStates = []string{protocol.HookStateRunning, protocol.HookStateNeedsInput, protocol.HookStateBlocked, protocol.HookStateWaiting, protocol.HookStateWaitingInput, protocol.HookStateWaitingReset, protocol.HookStateFailed, protocol.HookStateDone, protocol.HookStateClosed}
	linkStates    = []string{hub.LinkOnline, hub.LinkConnecting, hub.LinkBusy, hub.LinkOffline, hub.LinkError, hub.LinkDisabled}
	transports    = []string{protocol.SessionTransportLocal, protocol.SessionTransportDirect, protocol.SessionTransportTailscale, protocol.SessionTransportVia}
	// turnSecondsBuckets reach from a short answer to the hours that a long task takes.
	turnSecondsBuckets = []float64{1, 5, 15, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200, 14400}
)

// daemonMetrics counts what happens, and reads the state of the daemon whenever somebody asks. No label may hold a word that a user chose: no name, path, prompt, model or address.
type daemonMetrics struct {
	d        *Daemon
	registry *prometheus.Registry

	turns       *prometheus.CounterVec
	turnSeconds *prometheus.HistogramVec
	tokens      *prometheus.CounterVec
	webhooks    *prometheus.CounterVec

	sessions, clients, hosts, queue, terminals, workers *prometheus.Desc
	scheduleRuns, eventsSent                            *prometheus.Desc
}

func newDaemonMetrics(d *Daemon) *daemonMetrics {
	desc := func(name, help string, labels ...string) *prometheus.Desc {
		return prometheus.NewDesc("kaji_"+name, help, labels, nil)
	}
	counter := func(name, help string, labels ...string) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Name: "kaji_" + name, Help: help}, labels)
	}
	m := &daemonMetrics{
		d:           d,
		registry:    prometheus.NewRegistry(),
		turns:       counter("turns_total", "Turns that ended since the daemon started, by how they ended.", "provider", "outcome"),
		turnSeconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "kaji_turn_duration_seconds", Help: "How long the turns that ended took.", Buckets: turnSecondsBuckets}, []string{"provider"}),
		tokens:      counter("tokens_total", "Tokens that turns and compactions used since the daemon started.", "provider", "kind"),
		webhooks:    counter("webhooks_received_total", "Webhook deliveries that the daemon answered since it started, by the HTTP status of the answer.", "target", "code"),

		sessions:     desc("sessions", "Sessions that are not archived, by agent and state.", "provider", "state"),
		clients:      desc("connected_clients", "Apps, command lines and other daemons that are connected.", "transport"),
		hosts:        desc("linked_hosts", "Connected computers by the state of the link to them.", "state"),
		queue:        desc("queue_length", "What waits: prompts behind a turn, messages for a later time, schedule runs without a free slot, events that start schedules, workspaces without a host, and events of the outgoing webhooks.", "queue"),
		terminals:    desc("terminals", "Open terminals."),
		workers:      desc("agent_workers", "Agent worker processes that are attached."),
		scheduleRuns: desc("schedule_runs_total", "Schedule runs that ended since the daemon started, by how they ended.", "outcome"),
		eventsSent:   desc("webhook_events_sent_total", "Events of the outgoing webhooks since the daemon started: delivered to the receiver, or given up.", "outcome"),
	}
	build := prometheus.NewGauge(prometheus.GaugeOpts{Name: "kaji_build_info", Help: "The build of the daemon; always 1.", ConstLabels: prometheus.Labels{
		"version": Version, "channel": BuildChannel(), "commit": BuildCommit(), "os": runtime.GOOS, "arch": runtime.GOARCH,
	}})
	build.Set(1)
	m.registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), build, m.turns, m.turnSeconds, m.tokens, m.webhooks, m)
	return m
}

// Describe names what Collect reads.
func (m *daemonMetrics) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range []*prometheus.Desc{m.sessions, m.clients, m.hosts, m.queue, m.terminals, m.workers, m.scheduleRuns, m.eventsSent} {
		ch <- desc
	}
}

// Collect reads the state. What cannot be read is left out of this answer, and the rest still arrives.
func (m *daemonMetrics) Collect(ch chan<- prometheus.Metric) {
	d := m.d
	gauge := func(desc *prometheus.Desc, n int, labels ...string) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, float64(n), labels...)
	}
	counter := func(desc *prometheus.Desc, n int, labels ...string) {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, float64(n), labels...)
	}
	states, queued, later := map[string]map[string]int{}, 0, 0
	for _, s := range d.sessions.List("", false) {
		provider := providerLabel(s.Provider)
		if states[provider] == nil {
			states[provider] = map[string]int{}
		}
		states[provider][protocol.SessionHookState(s)]++
		queued, later = queued+len(s.QueuedMessages), later+len(s.LaterMessages)
	}
	for provider, counts := range states {
		for _, state := range sessionStates {
			gauge(m.sessions, counts[state], provider, state)
		}
	}
	clients := map[string]int{}
	for _, c := range d.clientsSnapshot() {
		if c.isAuthenticated() {
			clients[c.meta.transport]++
		}
	}
	for _, transport := range transports {
		gauge(m.clients, clients[transport], transport)
	}
	if hosts, err := d.listHosts(); err == nil {
		links := map[string]int{}
		for _, h := range hosts {
			links[h.Status]++
		}
		for _, state := range linkStates {
			gauge(m.hosts, links[state], state)
		}
	}
	gauge(m.terminals, len(d.terminals.List("")))
	if d.agentWorkers != nil {
		gauge(m.workers, d.agentWorkers.Count())
	}

	gauge(m.queue, queued, "prompts")
	gauge(m.queue, later, "later_messages")
	gauge(m.queue, len(d.schedules.Runtime().Waiting), "schedule_runs")
	if n, err := d.store.CountScheduleTriggers(); err == nil {
		gauge(m.queue, n, "schedule_events")
	}
	gauge(m.queue, d.placements.length(), "placements")
	gauge(m.queue, d.eventHooks.sender.Delivery().Waiting+d.control.sender.Delivery().Waiting, "webhook_events")

	runs := d.schedules.EndedRuns()
	for _, outcome := range runOutcomes {
		counter(m.scheduleRuns, runs[outcome], outcome)
	}
	delivered, lost := d.eventHooks.sender.Totals()
	d2, l2 := d.control.sender.Totals()
	counter(m.eventsSent, delivered+d2, "delivered")
	counter(m.eventsSent, lost+l2, "failed")
}

// turnUsed counts a turn or compaction that ended.
func (m *daemonMetrics) turnUsed(use session.TurnUse) {
	provider := providerLabel(use.Provider)
	if use.Outcome != session.TurnCompacted {
		m.turns.WithLabelValues(provider, use.Outcome).Inc()
		m.turnSeconds.WithLabelValues(provider).Observe(use.Duration.Seconds())
	}
	m.tokens.WithLabelValues(provider, "input").Add(float64(max(use.Tokens.InputTokens, 0)))
	m.tokens.WithLabelValues(provider, "cached_input").Add(float64(max(use.Tokens.CachedInputTokens, 0)))
	m.tokens.WithLabelValues(provider, "output").Add(float64(max(use.Tokens.OutputTokens, 0)))
}

// countWebhooks counts the answers of next.
func (m *daemonMetrics) countWebhooks(target string, next http.Handler) http.Handler {
	return promhttp.InstrumentHandlerCounter(m.webhooks.MustCurryWith(prometheus.Labels{"target": target}), next)
}

func (m *daemonMetrics) handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{ErrorHandling: promhttp.ContinueOnError})
}

// providerLabel is the ID of an agent that comes with Kaji. The user named the others, so they are one.
func providerLabel(id string) string {
	if providers.ShipsWithKaji(id) {
		return id
	}
	return "custom"
}
