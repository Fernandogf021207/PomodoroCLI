// Package history manages the append-only JSONL session record.
package history

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/wakeupfern/pomo/internal/ipc"
)

// Entry represents a single completed or interrupted session.
type Entry struct {
	Ts          string   `json:"ts"`            // RFC3339 completion timestamp
	Mode        ipc.Mode `json:"mode"`
	DurationS   int64    `json:"duration_s"`    // planned duration
	ElapsedS    int64    `json:"elapsed_s"`     // actual elapsed time
	Completed   bool     `json:"completed"`
	Interrupted bool     `json:"interrupted"`
}

// Append writes one history entry to path, creating the file if needed.
func Append(path string, e Entry) error {
	if e.Ts == "" {
		e.Ts = time.Now().UTC().Format(time.RFC3339)
	}

	b, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("history marshal: %w", err)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("history open: %w", err)
	}
	defer f.Close()

	_, err = fmt.Fprintf(f, "%s\n", b)
	return err
}

// Today returns all entries whose Ts timestamp falls within today (local time).
func Today(path string) ([]Entry, error) {
	entries, err := readAll(path)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	tomorrow := today.Add(24 * time.Hour)

	var out []Entry
	for _, e := range entries {
		ts, err := time.Parse(time.RFC3339, e.Ts)
		if err != nil {
			continue
		}
		if !ts.Before(today) && ts.Before(tomorrow) {
			out = append(out, e)
		}
	}
	return out, nil
}

// CompletedWorkToday returns the count of completed work sessions today.
func CompletedWorkToday(path string) (int, error) {
	entries, err := Today(path)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.Mode == ipc.ModeWork && e.Completed {
			n++
		}
	}
	return n, nil
}

// SummaryToday returns an ipc.TodayData derived from today's history.
func SummaryToday(path string) (ipc.TodayData, error) {
	entries, err := Today(path)
	if err != nil {
		return ipc.TodayData{}, err
	}

	var summary ipc.TodayData
	for _, e := range entries {
		te := ipc.TodayEntry{
			Ts:          e.Ts,
			Mode:        e.Mode,
			DurationS:   e.DurationS,
			Completed:   e.Completed,
			Interrupted: e.Interrupted,
		}
		summary.Entries = append(summary.Entries, te)
		if e.Mode == ipc.ModeWork {
			summary.TotalWorkS += e.ElapsedS
			if e.Completed {
				summary.CompletedWork++
			}
		} else {
			summary.TotalBreakS += e.ElapsedS
		}
	}
	return summary, nil
}

// readAll reads every line of the JSONL file.
// Missing file is treated as an empty history, not an error.
func readAll(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("history open: %w", err)
	}
	defer f.Close()

	var entries []Entry
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			// Skip malformed lines — don't break the whole read.
			continue
		}
		entries = append(entries, e)
	}
	return entries, scanner.Err()
}
