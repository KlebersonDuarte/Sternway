package verdict

import (
	"fmt"
	"time"
)

type Verdict string

const (
	Observing  Verdict = "Observing"
	Passed     Verdict = "Passed"
	Rejected   Verdict = "Rejected"
	RolledBack Verdict = "RolledBack"
	Held       Verdict = "Held"
	Superseded Verdict = "Superseded"
)

type Reason string

const (
	WaitingForCopies      Reason = "WaitingForCopies"
	Measuring             Reason = "Measuring"
	Healthy               Reason = "Healthy"
	TooManyErrors         Reason = "TooManyErrors"
	TooSlow               Reason = "TooSlow"
	CopiesRestart         Reason = "CopiesRestart"
	CopiesNotReady        Reason = "CopiesNotReady"
	ImageNotDownloaded    Reason = "ImageNotDownloaded"
	NotStable             Reason = "NotStable"
	NoRoom                Reason = "NoRoom"
	DependencyUnavailable Reason = "DependencyUnavailable"
	NoEvidence            Reason = "NoEvidence"
	NotEnoughRequests     Reason = "NotEnoughRequests"
	ExistedBefore         Reason = "ExistedBefore"
	NewerVersion          Reason = "NewerVersion"
	ApplicationRemoved    Reason = "ApplicationRemoved"
	ReturnedVersionIsBad  Reason = "ReturnedVersionIsBad"
	NothingToReturnTo     Reason = "NothingToReturnTo"
	ChangesDatabase       Reason = "ChangesDatabase"
	ReturnRefused         Reason = "ReturnRefused"
)

const (
	repetitions     = 2
	patience        = 3
	shortestWindow  = 15 * time.Second
	longestInterval = time.Minute
)

type Limits struct {
	ErrorPercent    float64
	Slow            time.Duration
	MinimumRequests float64
	ObserveFor      time.Duration
	ReadyWithin     time.Duration
	EvidenceWithin  time.Duration
	WarmUp          time.Duration
}

type Measurement struct {
	ErrorPercent float64
	Time95       time.Duration
}

type Evidence struct {
	Requests float64
	Now      Measurement
	Before   *Measurement
}

type Copies struct {
	Ready              bool
	Restarts           int
	ImageNotDownloaded bool
	NoRoom             bool
	Detail             string
}

type Dependency struct {
	Available bool
	Since     time.Time
}

type Reading struct {
	At         time.Time
	Copies     Copies
	Dependency Dependency
	Evidence   *Evidence
}

type State struct {
	WindowStart            time.Time
	ReadySince             time.Time
	NotReadySince          time.Time
	LastReading            time.Time
	LastEvidence           time.Time
	DependencyMissingSince time.Time
	RestartsBefore         int
	ErrorReadings          int
	SlowReadings           int
}

type Decision struct {
	Verdict Verdict
	Reason  Reason
	Message string
}

func Start(at time.Time) State {
	return State{WindowStart: at}
}

func (s State) Interrupted(at time.Time) bool {
	return !s.LastReading.IsZero() && (at.Before(s.LastReading) || at.Sub(s.LastReading) > longestInterval)
}

func (s State) Windows(at time.Time) (sinceStart, sinceLastReading time.Duration) {
	if s.Interrupted(at) {
		return shortestWindow, shortestWindow
	}
	last := s.LastReading
	if last.Before(s.WindowStart) {
		last = s.WindowStart
	}
	return max(at.Sub(s.WindowStart), shortestWindow), min(max(at.Sub(last), shortestWindow), longestInterval)
}

func Decide(state State, reading Reading, limits Limits) (State, Decision) {
	switch {
	case state.LastReading.IsZero():
		state = startWindow(state.WindowStart, reading)
	case state.Interrupted(reading.At):
		state = startWindow(reading.At, reading)
	}
	state.LastReading = reading.At

	if !reading.Dependency.Available {
		if state.DependencyMissingSince.IsZero() {
			state.DependencyMissingSince = reading.At
		}
		if reading.At.Sub(state.DependencyMissingSince) >= limits.EvidenceWithin {
			return state, Decision{Held, DependencyUnavailable, "A dependency of the application is not available, so the version is not to blame."}
		}
		return state, Decision{Observing, DependencyUnavailable, "A dependency of the application does not answer. Waiting for it."}
	}
	if !state.DependencyMissingSince.IsZero() || reading.Dependency.Since.After(state.WindowStart) {
		state = startWindow(reading.At, reading)
		return state, Decision{Observing, DependencyUnavailable, "A dependency of the application returned a moment ago. Measuring again from now."}
	}

	state.RestartsBefore = min(state.RestartsBefore, reading.Copies.Restarts)
	if restarts := reading.Copies.Restarts - state.RestartsBefore; restarts >= repetitions {
		return state, Decision{Rejected, CopiesRestart, join(fmt.Sprintf("A copy restarted %d times.", restarts), reading.Copies.Detail)}
	}

	state, enough := count(state, reading, limits)
	if decision, bad := blame(state, reading.Evidence, limits); bad {
		return state, decision
	}
	if !reading.Copies.Ready {
		return waitForCopies(state, reading, limits)
	}
	return judge(state, reading, limits, enough)
}

func startWindow(at time.Time, reading Reading) State {
	return State{WindowStart: at, LastReading: reading.At, LastEvidence: reading.At, RestartsBefore: reading.Copies.Restarts}
}

func count(state State, reading Reading, limits Limits) (State, bool) {
	if reading.Evidence == nil {
		return state, false
	}
	state.LastEvidence = reading.At
	enough := reading.Evidence.Requests >= limits.MinimumRequests
	warm := reading.Copies.Ready && !state.ReadySince.IsZero() && reading.At.Sub(state.ReadySince) >= limits.WarmUp+shortestWindow
	state.ErrorReadings = inARow(state.ErrorReadings, enough && reading.Evidence.Now.ErrorPercent > limits.ErrorPercent)
	state.SlowReadings = inARow(state.SlowReadings, enough && warm && reading.Evidence.Now.Time95 > limits.Slow)
	return state, enough
}

func blame(state State, evidence *Evidence, limits Limits) (Decision, bool) {
	if evidence == nil {
		return Decision{}, false
	}
	now, before := evidence.Now, evidence.Before
	switch {
	case state.ErrorReadings >= repetitions && before != nil && before.ErrorPercent > limits.ErrorPercent:
		return Decision{Held, ExistedBefore, fmt.Sprintf("%.1f%% of the answers are errors, but in the last approved version they were already %.1f%%.", now.ErrorPercent, before.ErrorPercent)}, true
	case state.ErrorReadings >= repetitions:
		return Decision{Rejected, TooManyErrors, join(fmt.Sprintf("%.1f%% of the answers are errors. The limit is %g%%.", now.ErrorPercent, limits.ErrorPercent), comparison(before, func(m Measurement) string { return fmt.Sprintf("%.1f%%", m.ErrorPercent) }))}, true
	case state.SlowReadings >= repetitions && before != nil && before.Time95 > limits.Slow:
		return Decision{Held, ExistedBefore, fmt.Sprintf("95%% of the requests take up to %s, but in the last approved version they already took %s.", round(now.Time95), round(before.Time95))}, true
	case state.SlowReadings >= repetitions:
		return Decision{Rejected, TooSlow, join(fmt.Sprintf("95%% of the requests take up to %s. The limit is %s.", round(now.Time95), limits.Slow), comparison(before, func(m Measurement) string { return round(m.Time95).String() }))}, true
	}
	return Decision{}, false
}

func comparison(before *Measurement, describe func(Measurement) string) string {
	if before == nil {
		return "There are no numbers of an approved version to compare."
	}
	return "In the last approved version: " + describe(*before) + "."
}

func waitForCopies(state State, reading Reading, limits Limits) (State, Decision) {
	state.ReadySince = time.Time{}
	state.LastEvidence = reading.At
	if state.NotReadySince.IsZero() {
		state.NotReadySince = reading.At
	}
	late := reading.At.Sub(state.NotReadySince) >= limits.ReadyWithin
	switch {
	case late && reading.Copies.NoRoom:
		return state, Decision{Held, NoRoom, join("The cluster has no room for the copies, so the version is not to blame.", reading.Copies.Detail)}
	case late && reading.Copies.ImageNotDownloaded:
		return state, Decision{Rejected, ImageNotDownloaded, join("The image was not downloaded.", reading.Copies.Detail)}
	case late:
		return state, Decision{Rejected, CopiesNotReady, join(fmt.Sprintf("The copies were not ready in %s.", limits.ReadyWithin), reading.Copies.Detail)}
	case reading.At.Sub(state.WindowStart) >= patience*limits.ReadyWithin:
		return state, Decision{Held, NotStable, join("The copies become ready and stop being ready again.", reading.Copies.Detail)}
	}
	return state, Decision{Observing, WaitingForCopies, join("Waiting for the copies to be ready.", reading.Copies.Detail)}
}

func judge(state State, reading Reading, limits Limits, enough bool) (State, Decision) {
	state.NotReadySince = time.Time{}
	if state.ReadySince.IsZero() {
		state.ReadySince = reading.At
	}
	if reading.Evidence == nil {
		if reading.At.Sub(state.LastEvidence) >= limits.EvidenceWithin {
			return state, Decision{Held, NoEvidence, "Prometheus did not give the numbers of this version."}
		}
		return state, Decision{Observing, NoEvidence, "Prometheus did not give the numbers of this version. Waiting."}
	}

	evidence := reading.Evidence
	suspicious := state.ErrorReadings > 0 || state.SlowReadings > 0
	observed := reading.At.Sub(state.ReadySince)
	if observed < limits.ObserveFor || suspicious || (!enough && observed < limits.EvidenceWithin) {
		return state, Decision{Observing, Measuring, fmt.Sprintf("%.0f requests measured.", evidence.Requests)}
	}
	if !enough {
		return state, Decision{Held, NotEnoughRequests, fmt.Sprintf("Only %.0f requests arrived. At least %.0f are necessary.", evidence.Requests, limits.MinimumRequests)}
	}
	return state, Decision{Passed, Healthy, fmt.Sprintf("%.0f requests, %.1f%% errors, 95%% answered in %s.", evidence.Requests, evidence.Now.ErrorPercent, round(evidence.Now.Time95))}
}

func inARow(count int, happened bool) int {
	if happened {
		return count + 1
	}
	return 0
}

func round(duration time.Duration) time.Duration {
	return duration.Round(time.Millisecond)
}

func join(sentence, detail string) string {
	if detail == "" {
		return sentence
	}
	return sentence + " " + detail
}
