package telemetry

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
)

// Mask replaces every redacted value.
const Mask = "[redacted]"

// urlSecrets matches the parts of a URL that may carry credentials: user-info and the query string.
var urlSecrets = regexp.MustCompile(`(://)[^/@\s]*@|\?[^\s"']*`)

// Redactor removes configured secrets, URL user-info and URL query strings from log records.
type Redactor struct {
	inner   slog.Handler
	replace *strings.Replacer
}

// NewRedactor wraps inner. Every non-empty secret is replaced wherever it appears.
func NewRedactor(inner slog.Handler, secrets []string) *Redactor {
	var pairs []string
	for _, s := range secrets {
		if s != "" {
			pairs = append(pairs, s, Mask)
		}
	}
	return &Redactor{inner: inner, replace: strings.NewReplacer(pairs...)}
}

// Scrub redacts one string.
func (r *Redactor) Scrub(s string) string {
	s = r.replace.Replace(s)
	return urlSecrets.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "://") {
			return "://" + Mask + "@"
		}
		return "?" + Mask
	})
}

// Enabled implements slog.Handler.
func (r *Redactor) Enabled(ctx context.Context, l slog.Level) bool { return r.inner.Enabled(ctx, l) }

// Handle implements slog.Handler.
func (r *Redactor) Handle(ctx context.Context, rec slog.Record) error {
	out := slog.NewRecord(rec.Time, rec.Level, r.Scrub(rec.Message), rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(r.attr(a))
		return true
	})
	return r.inner.Handle(ctx, out)
}

func (r *Redactor) attr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindGroup:
		g := v.Group()
		out := make([]any, 0, len(g))
		for _, x := range g {
			out = append(out, r.attr(x))
		}
		return slog.Group(a.Key, out...)
	case slog.KindString:
		return slog.String(a.Key, r.Scrub(v.String()))
	case slog.KindAny:
		if err, ok := v.Any().(error); ok {
			return slog.String(a.Key, r.Scrub(err.Error()))
		}
		return slog.String(a.Key, r.Scrub(v.String()))
	default:
		return slog.Attr{Key: a.Key, Value: v}
	}
}

// WithAttrs implements slog.Handler.
func (r *Redactor) WithAttrs(as []slog.Attr) slog.Handler {
	out := make([]slog.Attr, len(as))
	for i, a := range as {
		out[i] = r.attr(a)
	}
	return &Redactor{inner: r.inner.WithAttrs(out), replace: r.replace}
}

// WithGroup implements slog.Handler.
func (r *Redactor) WithGroup(name string) slog.Handler {
	return &Redactor{inner: r.inner.WithGroup(name), replace: r.replace}
}
