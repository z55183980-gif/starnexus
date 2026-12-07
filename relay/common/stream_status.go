package common

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

type StreamEndReason string

const (
	StreamEndReasonNone        StreamEndReason = ""
	StreamEndReasonDone        StreamEndReason = "done"
	StreamEndReasonTimeout     StreamEndReason = "timeout"
	StreamEndReasonClientGone  StreamEndReason = "client_gone"
	StreamEndReasonScannerErr  StreamEndReason = "scanner_error"
	StreamEndReasonHandlerStop StreamEndReason = "handler_stop"
	StreamEndReasonEOF         StreamEndReason = "eof"
	// StreamEndReasonIncomplete indicates that the upstream closed the stream
	// without reporting any billable usage. EOF is only considered normal when
	// the request produced a usable result.
	StreamEndReasonIncomplete StreamEndReason = "incomplete"
	StreamEndReasonPanic      StreamEndReason = "panic"
	StreamEndReasonPingFail   StreamEndReason = "ping_fail"
)

const maxStreamErrorEntries = 20

type StreamErrorEntry struct {
	Message   string
	Timestamp time.Time
}

type StreamStatus struct {
	EndReason StreamEndReason
	EndError  error

	mu         sync.Mutex
	Errors     []StreamErrorEntry
	ErrorCount int
}

func NewStreamStatus() *StreamStatus {
	return &StreamStatus{}
}

func (s *StreamStatus) SetEndReason(reason StreamEndReason, err error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if shouldReplaceStreamEndReason(s.EndReason, reason) {
		s.EndReason = reason
		s.EndError = err
	}
}

// MarkIncompleteIfEOF reclassifies an EOF that produced no usable result.
// Keeping the check and update under the same lock avoids racing the scanner
// and billing goroutines while preserving completed/error terminal reasons.
func (s *StreamStatus) MarkIncompleteIfEOF(err error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.EndReason == StreamEndReasonEOF {
		s.EndReason = StreamEndReasonIncomplete
		s.EndError = err
	}
}

func shouldReplaceStreamEndReason(current, next StreamEndReason) bool {
	if current == StreamEndReasonNone {
		return true
	}
	if current != StreamEndReasonDone && current != StreamEndReasonEOF {
		return false
	}
	if next == StreamEndReasonHandlerStop || next == StreamEndReasonPanic {
		return true
	}
	return false
}

func (s *StreamStatus) RecordError(msg string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ErrorCount++
	if len(s.Errors) < maxStreamErrorEntries {
		s.Errors = append(s.Errors, StreamErrorEntry{
			Message:   msg,
			Timestamp: time.Now(),
		})
	}
}

func (s *StreamStatus) HasErrors() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ErrorCount > 0
}

func (s *StreamStatus) TotalErrorCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ErrorCount
}

func (s *StreamStatus) IsNormalEnd() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.EndReason.isNormal()
}

func (reason StreamEndReason) isNormal() bool {
	return reason == StreamEndReasonDone || reason == StreamEndReasonEOF || reason == StreamEndReasonHandlerStop
}

// LogStatus classifies the stream for usage and operational logs.
func (s *StreamStatus) LogStatus() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.ErrorCount > 0:
		return "error"
	case s.EndReason == StreamEndReasonClientGone:
		return "cancelled"
	case s.EndReason.isNormal():
		return "ok"
	default:
		return "error"
	}
}

func (s *StreamStatus) Summary() string {
	if s == nil {
		return "StreamStatus<nil>"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := &strings.Builder{}
	fmt.Fprintf(b, "reason=%s", s.EndReason)
	if s.EndError != nil {
		fmt.Fprintf(b, " end_error=%q", s.EndError.Error())
	}
	if s.ErrorCount > 0 {
		fmt.Fprintf(b, " soft_errors=%d", s.ErrorCount)
	}
	return b.String()
}
