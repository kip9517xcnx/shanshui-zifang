package desktop

import "io"

// redactingWriter is applied to the single log sink so every caller is
// covered, including browserhost stderr forwarding and error strings. The
// redaction rules live in logs_export.go and are shared with log export.
type redactingWriter struct {
	w io.Writer
}

func (w redactingWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(w.w, redactLogText(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func appLogOutput(file io.Writer, live chan string, stderr io.Writer) io.Writer {
	// A Windows GUI launch can have no stderr. Deliver the file and UI entries first.
	return redactingWriter{w: io.MultiWriter(file, &logBroadcast{ch: live}, stderr)}
}
