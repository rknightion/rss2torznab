// Package tracker is the only code that sends requests to the tracker site.
package tracker

import (
	"fmt"
	"net/http"
	"time"
)

// Purpose says why a request is made.
type Purpose int

// Request purposes.
const (
	PurposePoll Purpose = iota
	PurposeDownload
)

func (p Purpose) String() string {
	if p == PurposeDownload {
		return "download"
	}
	return "poll"
}

// Class is how a reply was classified.
type Class int

// Reply classes. See the design's classification table.
const (
	ClassOK          Class = iota
	ClassBlockPage         // 200 the caller rejected, or a 3xx
	ClassChallenge         // Cloudflare challenge or block
	ClassAuthFailed        // feed 401, 404, 410 or non-Cloudflare 403
	ClassGone              // download 404/410
	ClassRateLimited       // 429
	ClassError             // other 4xx
	ClassTransient         // 5xx, timeout, connection error
	ClassRefused           // download 401 or non-Cloudflare 403
)

var classNames = [...]string{"ok", "block_page", "challenge", "auth_failed", "gone", "rate_limited", "error", "transient", "refused"}

func (c Class) String() string {
	if int(c) < len(classNames) {
		return classNames[c]
	}
	return fmt.Sprintf("class(%d)", int(c))
}

// Response is a classified reply. Body is capped by the client.
type Response struct {
	Status       int
	Header       http.Header
	Body         []byte
	Class        Class
	BlockedUntil time.Time // gate deadline after this reply caused a block; zero otherwise
}

// ErrBlocked is returned without sending when the gate is blocked.
type ErrBlocked struct {
	Until  time.Time
	Reason string
}

func (e *ErrBlocked) Error() string {
	return fmt.Sprintf("tracker blocked until %s (%s)", e.Until.UTC().Format(time.RFC3339), e.Reason)
}

// ErrWaitTooLong is returned without sending when the queue wait would pass the caller's limit.
type ErrWaitTooLong struct{ ExpectedStart time.Time }

func (e *ErrWaitTooLong) Error() string {
	return fmt.Sprintf("tracker queue wait too long; expected start %s", e.ExpectedStart.UTC().Format(time.RFC3339))
}

// ErrAuthFailed is returned without sending once the tracker has rejected the credentials.
type ErrAuthFailed struct{}

func (e *ErrAuthFailed) Error() string {
	return "tracker rejected the credentials; fix the config and restart"
}
