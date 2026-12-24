package webui

import (
	"fmt"
	"time"

	"github.com/rknightion/rss2torznab/internal/ratelimit"
	"github.com/rknightion/rss2torznab/internal/store"
)

// verdict is a status from the design system's closed vocabulary with a plain-language note.
type verdict struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

const (
	statusOK      = "ok"
	statusWarn    = "warn"
	statusFail    = "fail"
	statusRunning = "running"
	statusQueued  = "queued"
	statusRetired = "retired"
	statusInfo    = "info"
)

const (
	// attemptMax is longer than any poll can run, so an older "attempting" was cut short.
	attemptMax = 5 * time.Minute
	// overdueAfter is how late a poll may start before it is worth a warning. Polls queue at the gate.
	overdueAfter = 15 * time.Minute
)

// feedVerdict rolls a feed's persisted state into one status. earliest is the soonest this process
// could have started the feed's first poll, so a restart does not make a feed look overdue.
func feedVerdict(st store.FeedState, gate ratelimit.GateState, earliest, now time.Time) verdict {
	switch {
	case gate.AuthFailed:
		return verdict{statusFail, "The site refused the RSS key"}
	case st.LastAttemptAt.IsZero():
		return verdict{statusQueued, "Waiting for the first poll"}
	case st.LastStatus == "attempting":
		if now.Sub(st.LastAttemptAt) < attemptMax {
			return verdict{statusRunning, "Polling now"}
		}
		return verdict{statusWarn, "The last poll was interrupted"}
	case st.LastStatus == "auth_failed":
		return verdict{statusQueued, "Waiting to try the new RSS key"}
	case st.LastStatus == "ok":
		due := st.NextPollAt
		if earliest.After(due) {
			due = earliest
		}
		if !st.NextPollAt.IsZero() && now.Sub(due) > overdueAfter {
			return verdict{statusWarn, "The next poll is overdue"}
		}
		return verdict{statusOK, ""}
	}
	return verdict{statusWarn, failedPoll(st)}
}

func failedPoll(st store.FeedState) string {
	why := "The last poll failed"
	switch st.LastStatus {
	case "blocked":
		why = "Held back while the site is blocked"
	case "store_error":
		why = "The items could not be stored"
	case "rate_limited":
		why = "The site asked for fewer requests"
	case "challenge", "block_page":
		why = "The site answered with a block page"
	}
	if st.Failures > 1 {
		why += fmt.Sprintf(", %d times in a row", st.Failures)
	}
	return why
}

func gateVerdict(g ratelimit.GateState, now time.Time) verdict {
	switch {
	case g.AuthFailed:
		return verdict{statusFail, "The site refused the RSS key. Every request is stopped"}
	case g.BlockedUntil.After(now):
		return verdict{statusWarn, "Requests are paused"}
	}
	return verdict{statusOK, ""}
}

// releaseVerdict says whether the Torznab side serves a release, and why not.
func releaseVerdict(h store.Hit, serving store.Filter) verdict {
	if h.Release.GoneAt != nil {
		return verdict{statusRetired, "No longer on the site"}
	}
	if why := hiddenBecause(h, serving); why != "" {
		return verdict{statusInfo, why}
	}
	if h.Keys.Forms == 0 {
		return verdict{statusWarn, "Title not recognised, served as is"}
	}
	return verdict{statusOK, ""}
}

func hiddenBecause(h store.Hit, f store.Filter) string {
	typed := false
	for _, t := range f.Types {
		typed = typed || t == h.Release.Type
	}
	if !typed {
		return "Not served, type has no category"
	}
	if id := h.Release.CategoryID; id != nil {
		for _, x := range f.ExcludeCategoryIDs {
			if x == *id {
				return "Not served, category excluded"
			}
		}
	}
	return ""
}

// alert is one thing that needs attention.
type alert struct {
	Status string `json:"status"`
	Text   string `json:"text"`
}

// alerts lists what needs attention, worst first.
func alerts(gate ratelimit.GateState, feeds []feedView, recentGaps int, catFailedAt time.Time, catHasGood bool, qbitFailedAt, now time.Time) []alert {
	out := []alert{}
	if gate.AuthFailed {
		// Every feed fails for the same reason, so this one line says it for all of them.
		out = append(out, alert{statusFail, "The site refused the RSS key, so every request is stopped. Set a new key and restart. Stored releases are still served."})
	} else if gate.BlockedUntil.After(now) {
		out = append(out, alert{statusWarn, "Requests to the site are paused until " + gate.BlockedUntil.UTC().Format("15:04 MST on 2 January") + ". They start again without any action. Stored releases are still served."})
	}
	if !gate.AuthFailed {
		for _, f := range feeds {
			if f.Verdict.Status == statusWarn {
				out = append(out, alert{statusWarn, "Feed " + f.Name + ": " + f.Verdict.Note + "."})
			}
		}
	}
	if !catFailedAt.IsZero() {
		msg := "Sonarr catalogue refresh failed at " + catFailedAt.UTC().Format("15:04 MST on 2 January") + "."
		if catHasGood {
			msg += " The last good catalogue stays in use."
		}
		out = append(out, alert{statusWarn, msg})
	}
	if !qbitFailedAt.IsZero() {
		out = append(out, alert{statusWarn, "qBittorrent rename failed at " + qbitFailedAt.UTC().Format("15:04 MST on 2 January") + "."})
	}
	switch {
	case recentGaps == 1:
		out = append(out, alert{statusWarn, "1 possible gap in the last 24 hours. Some releases may have been missed."})
	case recentGaps > 1:
		out = append(out, alert{statusWarn, fmt.Sprintf("%d possible gaps in the last 24 hours. Some releases may have been missed.", recentGaps)})
	}
	return out
}
