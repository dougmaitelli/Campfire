package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

const logMonitorInterval = 3 * time.Second
const logReconcileInterval = 30 * time.Second
const logLineLimit = 64 << 10
const logHistoryLimit = model.LogAlertHistoryLimit

type logProvider interface {
	FollowLogOutput(context.Context, string, time.Time, func(string) error) error
}

// FollowLogOutput streams timestamped output starting at the monitor's saved cursor.
func (Docker) FollowLogOutput(ctx context.Context, name string, since time.Time, emit func(string) error) error {
	command, err := dockerCommand(ctx, "logs", "--timestamps", "--follow", "--since", since.Format(time.RFC3339Nano), name)
	if err != nil {
		return err
	}

	return followCommand(ctx, command, emit)
}

type logSourceState struct {
	ContainerID     string               `json:"container_id"`
	StartedAt       time.Time            `json:"started_at"`
	ExecutionID     string               `json:"execution_id"`
	Cursor          time.Time            `json:"cursor"`
	Ready           bool                 `json:"ready"`
	ImportedThrough map[string]time.Time `json:"imported_through,omitempty"`
}

type logMonitorState struct {
	// A migrated installer can have a current occurrence without a container to follow.
	ImportedInstallerExecution string                             `json:"imported_installer_execution,omitempty"`
	ReadinessKey               string                             `json:"readiness_key"`
	Conditions                 string                             `json:"conditions"`
	Sources                    map[model.LogPhase]*logSourceState `json:"sources"`
	Alerts                     []model.DetectedLogAlert           `json:"alerts"`
}

func (s *logMonitorState) executions() map[model.LogPhase]string {
	ids := make(map[model.LogPhase]string, 2)
	if s.ImportedInstallerExecution != "" {
		ids[model.LogInstallation] = s.ImportedInstallerExecution
	}

	for phase, source := range s.Sources {
		if source != nil {
			ids[phase] = source.ExecutionID
		}
	}

	return ids
}

type compiledLogAlert struct {
	definition model.LogAlert
	key        string
	matcher    model.LogMatcher
}

type logMonitor struct {
	mu           sync.Mutex
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	host         ObservationHost
	provider     logProvider
	filename     string
	serverID     string
	definition   string
	readiness    model.LogMatcher
	rules        []compiledLogAlert
	state        logMonitorState
	failure      string
	sourceErrors map[model.LogPhase]string
	wake         chan struct{}
	lastSave     time.Time
}

func logHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func (c ProcessState) executionID() string {
	if c.ID == "" || c.StartedAt.IsZero() {
		return ""
	}

	return logHash(c.ID + "\x00" + c.StartedAt.Format(time.RFC3339Nano))
}

// SupportsLogMonitoring distinguishes the real streaming runtime from adapters.
func (m *Manager) SupportsLogMonitoring() bool {
	_, ok := m.hostProvider().(logProvider)
	return ok
}

// WatchLogs starts one shared readiness/error monitor per saved deployment.
// It follows the Spark process lifetime, independently of panel connections.
func (m *Manager) WatchLogs(d model.Deployment) error {
	if !utils.IsValidResourceID(d.ServerID) {
		return errors.New("invalid monitoring server identity")
	}

	entry, err := m.loadState(d.ServerID)
	if err != nil {
		return err
	}

	entry.mu.Lock()
	deleted := entry.Status.State == model.RuntimeStateDeleted
	entry.mu.Unlock()

	if deleted {
		return nil
	}

	m.logMu.Lock()
	defer m.logMu.Unlock()

	return m.watchLogsLocked(d)
}

func (m *Manager) watchLogsLocked(d model.Deployment) error {
	provider, ok := m.hostProvider().(logProvider)
	if !ok {
		if len(d.Ember.LogAlerts) > 0 {
			return errors.New("runtime does not support log monitoring")
		}

		return nil
	}

	data, err := json.Marshal(d.Ember)
	if err != nil {
		return err
	}

	if m.ctx.Err() != nil {
		return errors.New("runtime is shutting down")
	}

	if m.logMonitors == nil {
		m.logMonitors = make(map[string]*logMonitor)
	}

	if previous := m.logMonitors[d.ServerID]; previous != nil {
		if previous.definition == string(data) {
			return nil
		}

		previous.cancel()
		<-previous.done
		delete(m.logMonitors, d.ServerID)
	}

	if d.Ember.Ready == "" && d.Ember.Readiness == nil && len(d.Ember.LogAlerts) == 0 {
		return nil
	}

	ctx, cancel := context.WithCancel(m.ctx)
	monitor := &logMonitor{ctx: ctx, cancel: cancel, done: make(chan struct{}), host: m.containers(), provider: provider, filename: filepath.Join(m.root(d.ServerID), "log-state.json"), serverID: d.ServerID, definition: string(data), readiness: d.Ember.ReadinessMatcher()}
	monitor.state.Sources = make(map[model.LogPhase]*logSourceState)
	monitor.sourceErrors = make(map[model.LogPhase]string)
	monitor.wake = make(chan struct{}, 1)

	monitor.restoreState()

	keys := []string{}

	for _, rule := range d.Ember.LogAlerts {
		key := rule.Key()
		keys = append(keys, key)
		monitor.rules = append(monitor.rules, compiledLogAlert{definition: rule, key: key, matcher: model.CompileLogMatcher(rule.Any)})
	}

	slices.Sort(keys)

	readyKey := readinessKey(d.Ember)

	conditions, _ := json.Marshal([]any{readyKey, keys})
	if monitor.state.Conditions != string(conditions) {
		// New conditions must replay retained output, while the occurrence key
		// keeps previously detected and dismissed rules from firing again.
		for _, source := range monitor.state.Sources {
			if source != nil {
				source.Cursor = source.StartedAt
				if monitor.state.ReadinessKey != readyKey {
					source.Ready = false
				}
			}
		}

		monitor.state.Conditions = string(conditions)
	}

	monitor.state.ReadinessKey = readyKey

	m.logMonitors[d.ServerID] = monitor
	go monitor.run()

	return nil
}

func readinessKey(def model.RuntimeDefinition) string {
	rule := model.LogAlert{Any: []model.LogMatch{{Value: def.Ready}}}
	if def.Readiness != nil {
		rule.Any = def.Readiness.Any
	}

	return rule.Key()
}

func (m *logMonitor) restoreState() {
	file, err := os.Open(m.filename)
	if errors.Is(err, os.ErrNotExist) {
		return
	}

	if err != nil {
		m.failure = "Saved console monitoring state could not be read. Monitoring resumed from retained Docker logs."
		return
	}

	defer func() { _ = file.Close() }()

	stored, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		m.failure = "Saved console monitoring state could not be read. Monitoring resumed from retained Docker logs."
		return
	}

	var state logMonitorState

	valid := len(stored) <= 1<<20 && json.Unmarshal(stored, &state) == nil && state.Sources != nil && len(state.Sources) <= 2 && len(state.Alerts) <= logHistoryLimit

	if valid {
		for _, source := range state.Sources {
			if source == nil || (ProcessState{ID: source.ContainerID, StartedAt: source.StartedAt}).executionID() != source.ExecutionID || source.Cursor.Before(source.StartedAt) {
				valid = false
				break
			}
		}
	}

	if valid && (model.LogObservation{Executions: state.executions(), Alerts: state.Alerts}).Validate() == nil {
		m.state = state
		return
	}

	quarantine := m.filename + ".corrupt-" + time.Now().UTC().Format("20060102T150405.000000000")
	if err := os.Rename(m.filename, quarantine); err != nil {
		m.failure = "Invalid console monitoring state could not be quarantined. Monitoring resumed from retained Docker logs."
		return
	}

	m.failure = "Invalid console monitoring state was quarantined. Monitoring resumed from retained Docker logs."
}

func (m *Manager) stopLogMonitor(id string) {
	m.logMu.Lock()
	defer m.logMu.Unlock()

	m.stopLogMonitorLocked(id)
}

func (m *Manager) stopLogMonitorLocked(id string) {
	if monitor := m.logMonitors[id]; monitor != nil {
		monitor.cancel()
		<-monitor.done
		delete(m.logMonitors, id)
	}
}

func (m *Manager) logSnapshot(id string) (*model.LogObservation, bool, bool) {
	m.logMu.Lock()
	monitor := m.logMonitors[id]
	m.logMu.Unlock()

	if monitor == nil {
		return nil, false, false
	}

	monitor.mu.Lock()
	defer monitor.mu.Unlock()

	observation := &model.LogObservation{Executions: monitor.state.executions(), Alerts: append([]model.DetectedLogAlert{}, monitor.state.Alerts...), Error: monitor.failure}
	if observation.Error == "" {
		for _, phase := range []model.LogPhase{model.LogRuntime, model.LogInstallation} {
			if monitor.sourceErrors[phase] != "" {
				observation.Error = monitor.sourceErrors[phase]
				break
			}
		}
	}

	source := monitor.state.Sources[model.LogRuntime]

	return observation, source != nil && source.Ready, true
}

func (m *Manager) wakeLogMonitor(id string) {
	m.logMu.Lock()
	defer m.logMu.Unlock()

	if monitor := m.logMonitors[id]; monitor != nil {
		select {
		case monitor.wake <- struct{}{}:
		default:
		}
	}
}

// Drain before removing the installer so even sub-second installations use the
// same matching and deduplication path as the live stream.
func (m *Manager) drainInstallerLogs(id string) {
	m.logMu.Lock()
	monitor := m.logMonitors[id]
	m.logMu.Unlock()

	if monitor == nil {
		return
	}

	needed := false
	for _, rule := range monitor.rules {
		needed = needed || rule.definition.Phase == "" || rule.definition.Phase == model.LogInstallation
	}

	if !needed {
		return
	}

	ctx, cancel := context.WithTimeout(monitor.ctx, 15*time.Second)
	defer cancel()

	name := container(id) + "-install"

	source, err := observeProcess(ctx, monitor.host, name)
	if err == nil && source.executionID() != "" {
		monitor.mu.Lock()
		state := monitor.sourceLocked(model.LogInstallation, source)
		since := state.Cursor
		monitor.mu.Unlock()
		err = monitor.followSource(ctx, name, since, model.LogInstallation, source.executionID())
	}

	if err != nil {
		monitor.mu.Lock()
		monitor.failure = "Installer console monitoring could not finish before cleanup."
		monitor.mu.Unlock()
	}
}

func (m *logMonitor) sourceLocked(phase model.LogPhase, source ProcessState) *logSourceState {
	state := m.state.Sources[phase]
	if state == nil || state.ExecutionID != source.executionID() {
		state = &logSourceState{ContainerID: source.ID, StartedAt: source.StartedAt, ExecutionID: source.executionID(), Cursor: source.StartedAt}

		m.state.Sources[phase] = state
		if phase == model.LogInstallation {
			m.state.ImportedInstallerExecution = ""
		}

		m.saveLocked()
	}

	return state
}

func (m *logMonitor) run() {
	defer close(m.done)

	var workers sync.WaitGroup

	for _, phase := range []model.LogPhase{model.LogRuntime, model.LogInstallation} {
		needed := phase == model.LogRuntime
		for _, rule := range m.rules {
			needed = needed || rule.definition.Phase == "" || rule.definition.Phase == phase
		}

		if !needed {
			continue
		}

		workers.Add(1)
		go func() { defer workers.Done(); m.runSource(phase) }()
	}

	workers.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()

	m.saveLocked()
}

func (m *logMonitor) runSource(phase model.LogPhase) {
	name := container(m.serverID)

	var wake <-chan struct{}
	if phase == model.LogRuntime {
		wake = m.wake
	}

	if phase == model.LogInstallation {
		name += "-install"
	}

	var cancel context.CancelFunc

	var streamDone <-chan bool

	var execution, completed string

	stop := func() {
		if cancel != nil {
			cancel()
			<-streamDone
			cancel, streamDone = nil, nil
		}
	}
	defer stop()

	for {
		ctx, finish := context.WithTimeout(m.ctx, 3*time.Second)
		source, err := observeProcess(ctx, m.host, name)

		finish()
		m.mu.Lock()
		if err != nil {
			m.sourceErrors[phase] = "Console monitoring could not inspect its Docker log source; retrying."
		} else {
			delete(m.sourceErrors, phase)
		}
		m.mu.Unlock()

		if err == nil && source.ID != "" && !source.StartedAt.IsZero() {
			key := source.executionID()
			if key != execution {
				stop()

				execution, completed = key, ""
			}

			if cancel == nil && (source.Running || completed != execution) {
				m.mu.Lock()

				state := m.sourceLocked(phase, source)

				since := state.Cursor
				m.mu.Unlock()

				cancel, streamDone = m.startSource(name, since, phase, execution)
			}
		}

		delay := logMonitorInterval
		if err == nil && source.ID != "" && (cancel != nil || completed == execution) {
			delay = logReconcileInterval
		}

		timer := time.NewTimer(delay)
		select {
		case <-m.ctx.Done():
			timer.Stop()
			return
		case success := <-streamDone:
			timer.Stop()
			cancel()
			cancel, streamDone = nil, nil

			if success {
				completed = execution
			} else if m.ctx.Err() == nil {
				m.mu.Lock()
				m.sourceErrors[phase] = "Console monitoring was interrupted; retrying from retained Docker logs."
				m.mu.Unlock()
			}

			select {
			case <-m.ctx.Done():
				return
			case <-time.After(time.Second):
			}
		case <-timer.C:
		case <-wake:
			timer.Stop()
		}
	}
}

func (m *logMonitor) startSource(name string, since time.Time, phase model.LogPhase, execution string) (context.CancelFunc, <-chan bool) {
	ctx, cancel := context.WithCancel(m.ctx)
	done := make(chan bool, 1)

	go func() {
		defer cancel()

		done <- m.followSource(ctx, name, since, phase, execution) == nil
	}()

	return cancel, done
}

func (m *logMonitor) followSource(ctx context.Context, name string, since time.Time, phase model.LogPhase, execution string) error {
	pending := ""
	discarding := false
	emit := func(text string) error {
		for len(text) > 0 {
			line, rest, found := strings.Cut(text, "\n")
			if len(pending)+len(line) > logLineLimit {
				discarding, pending = true, ""

				m.mu.Lock()
				m.failure = "A console line exceeded the 64 KiB matching limit and was skipped."
				m.mu.Unlock()
			}

			if !discarding {
				pending += line
			}

			if !found {
				break
			}

			if !discarding {
				m.consumeLine(phase, execution, pending)
			}

			pending, discarding, text = "", false, rest
		}

		return nil
	}

	err := m.provider.FollowLogOutput(ctx, name, since, emit)
	if err == nil && pending != "" && !discarding {
		m.consumeLine(phase, execution, pending)
	}

	return err
}

func (m *logMonitor) consumeLine(phase model.LogPhase, execution, text string) {
	stamp, line, ok := strings.Cut(text, " ")
	if !ok {
		return
	}

	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	source := m.state.Sources[phase]
	if source == nil || source.ExecutionID != execution || at.Before(source.StartedAt) {
		return
	}

	line = strings.TrimSuffix(line, "\r")

	changed := false
	if phase == model.LogRuntime && !source.Ready && m.readiness.Matches(line) {
		source.Ready, changed = true, true
	}

	for _, rule := range m.rules {
		if rule.definition.Phase != "" && rule.definition.Phase != phase {
			continue
		}

		if !at.After(source.ImportedThrough[rule.key]) {
			continue
		}

		id := logHash(m.serverID + "\x00" + execution + "\x00" + rule.key)

		seen := false

		for _, alert := range m.state.Alerts {
			if alert.ExecutionID == execution && alert.RuleKey == rule.key && alert.Phase == phase {
				seen = true
				break
			}
		}

		if seen || !rule.matcher.Matches(line) {
			continue
		}

		evidence := model.LogEvidence(line)

		m.state.Alerts = append(m.state.Alerts, model.DetectedLogAlert{ID: id, RuleKey: rule.key, ExecutionID: execution, Phase: phase, Title: rule.definition.Title, Message: rule.definition.Message, Severity: rule.definition.Severity, Action: rule.definition.Action, DetectedAt: at.Unix(), Line: evidence})
		m.state.Alerts = model.RetainLogAlerts(m.state.Alerts)

		changed = true
	}

	if at.After(source.Cursor) {
		source.Cursor = at
	}

	if changed || time.Since(m.lastSave) >= time.Second {
		m.saveLocked()
	}
}

func (m *logMonitor) saveLocked() {
	data, err := json.Marshal(m.state)
	if err == nil {
		err = writeAtomic(m.filename, data, 0600)
	}

	if err != nil {
		m.failure = "Log monitoring state could not be saved. Check the Spark's storage."
	}

	m.lastSave = time.Now()
}
