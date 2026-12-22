package log

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
)

var (
	mu       sync.RWMutex
	levelVar = new(slog.LevelVar)
	base     = newLogger(os.Stdout, "text")
)

func newLogger(w io.Writer, format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: levelVar}
	var handler slog.Handler
	if strings.EqualFold(format, "json") {
		handler = slog.NewJSONHandler(w, opts)
	} else {
		handler = slog.NewTextHandler(w, opts)
	}
	return slog.New(handler)
}

// Init configures the global logger with the given level ("debug", "info",
// "warn", "error") and format ("text" or "json").
func Init(level, format string) error {
	return InitWithWriter(os.Stdout, level, format)
}

// InitWithWriter configures the global logger writing to w.
func InitWithWriter(w io.Writer, level, format string) error {
	if w == nil {
		w = os.Stdout
	}
	if err := SetLevel(level); err != nil {
		return err
	}
	l := newLogger(w, format)
	mu.Lock()
	base = l
	mu.Unlock()
	slog.SetDefault(l)
	return nil
}

// SetLevel updates the active log level dynamically.
func SetLevel(level string) error {
	if level == "" {
		levelVar.Set(slog.LevelInfo)
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		levelVar.Set(slog.LevelDebug)
	case "info":
		levelVar.Set(slog.LevelInfo)
	case "warn", "warning":
		levelVar.Set(slog.LevelWarn)
	case "error":
		levelVar.Set(slog.LevelError)
	default:
		return fmt.Errorf("invalid log level %q (want debug|info|warn|error)", level)
	}
	return nil
}

// Header is a scoped logger carrying a component name and optional structured attributes.
type Header struct {
	logger *slog.Logger
}

// NewHeader returns a scoped logger tagged with the given component name.
func NewHeader(component string) *Header {
	mu.RLock()
	b := base
	mu.RUnlock()
	return &Header{logger: b.With("component", component)}
}

// With returns a child Header with additional structured key-value pairs.
func (h *Header) With(args ...any) *Header {
	return &Header{logger: h.get().With(args...)}
}

func (h *Header) get() *slog.Logger {
	if h != nil && h.logger != nil {
		return h.logger
	}
	mu.RLock()
	b := base
	mu.RUnlock()
	return b
}

func (h *Header) Debug(msg string, args ...any) {
	h.get().Debug(msg, args...)
}

func (h *Header) Info(msg string, args ...any) {
	h.get().Info(msg, args...)
}

func (h *Header) Warn(msg string, args ...any) {
	h.get().Warn(msg, args...)
}

func (h *Header) Error(msg string, args ...any) {
	h.get().Error(msg, args...)
}

func (h *Header) Debugf(format string, args ...any) {
	h.get().Debug(fmt.Sprintf(format, args...))
}

func (h *Header) Infof(format string, args ...any) {
	h.get().Info(fmt.Sprintf(format, args...))
}

func (h *Header) Warnf(format string, args ...any) {
	h.get().Warn(fmt.Sprintf(format, args...))
}

func (h *Header) Errorf(format string, args ...any) {
	h.get().Error(fmt.Sprintf(format, args...))
}

func (h *Header) Fatalf(format string, args ...any) {
	h.get().Error(fmt.Sprintf(format, args...))
	os.Exit(1)
}

func Debugf(h *Header, format string, args ...any) { h.Debugf(format, args...) }
func Infof(h *Header, format string, args ...any)  { h.Infof(format, args...) }
func Warnf(h *Header, format string, args ...any)  { h.Warnf(format, args...) }
func Errorf(h *Header, format string, args ...any) { h.Errorf(format, args...) }
func Fatalf(h *Header, format string, args ...any) { h.Fatalf(format, args...) }
