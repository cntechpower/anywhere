package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/olekukonko/tablewriter"

	"github.com/cntechpower/anywhere/pkg/client"
)

const (
	exitOK       = 0
	exitGeneric  = 1
	exitUsage    = 2
	exitAuth     = 3
	exitNotFound = 4
	exitConflict = 5
)

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func errUsage(format string, args ...interface{}) error {
	return usageError{msg: fmt.Sprintf(format, args...)}
}

func isTTY(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func useJSON(outputFlag string, out io.Writer) bool {
	switch outputFlag {
	case "json":
		return true
	case "table":
		return false
	default:
		if env := os.Getenv("ANYWHERE_OUTPUT"); env == "json" {
			return true
		} else if env == "table" {
			return false
		}
		// Default to JSON when stdout is not a TTY (AI agents, scripts, pipes).
		return !isTTY(out)
	}
}

func exitCodeFor(err error) int {
	if err == nil {
		return exitOK
	}
	var ue usageError
	if errors.As(err, &ue) {
		return exitUsage
	}
	var ae *client.APIError
	if errors.As(err, &ae) {
		switch ae.StatusCode {
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			return exitUsage
		case http.StatusUnauthorized, http.StatusForbidden:
			return exitAuth
		case http.StatusNotFound:
			return exitNotFound
		case http.StatusConflict:
			return exitConflict
		}
	}
	return exitGeneric
}

func writeJSON(w io.Writer, v interface{}) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func writeTable(w io.Writer, headers []string, rows [][]string) error {
	t := tablewriter.NewTable(w)
	hdrs := make([]any, len(headers))
	for i, h := range headers {
		hdrs[i] = h
	}
	t.Header(hdrs...)
	for _, r := range rows {
		row := make([]any, len(r))
		for i, c := range r {
			row[i] = c
		}
		if err := t.Append(row...); err != nil {
			return err
		}
	}
	return t.Render()
}

func writeError(errOut io.Writer, jsonMode bool, err error) {
	code := exitCodeFor(err)
	if jsonMode {
		payload := map[string]interface{}{
			"error":     err.Error(),
			"exit_code": code,
		}
		var ae *client.APIError
		if errors.As(err, &ae) {
			payload["http_status"] = ae.StatusCode
		}
		_ = writeJSON(errOut, payload)
		return
	}
	_, _ = fmt.Fprintf(errOut, "Error: %v\n", err)
}
