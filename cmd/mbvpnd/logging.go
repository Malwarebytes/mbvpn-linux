package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	log "github.com/sirupsen/logrus"
)

// journalFormatter prefixes each line with a syslog priority. systemd strips
// the prefix and assigns the corresponding journal priority; other supervisors
// can still consume the output as plain text.
type journalFormatter struct {
	text log.TextFormatter
}

func startupFailure(err error) *log.Entry {
	reason := "system error"
	switch {
	case errors.Is(err, os.ErrPermission):
		reason = "permission denied"
	case errors.Is(err, os.ErrNotExist):
		reason = "not found"
	case errors.Is(err, os.ErrExist):
		reason = "already exists"
	}
	return log.WithField("reason", reason)
}

func (f *journalFormatter) Format(entry *log.Entry) ([]byte, error) {
	line, err := f.text.Format(entry)
	if err != nil {
		return nil, err
	}
	priority := 6 // informational
	switch entry.Level {
	case log.PanicLevel, log.FatalLevel:
		priority = 2
	case log.ErrorLevel:
		priority = 3
	case log.WarnLevel:
		priority = 4
	case log.DebugLevel, log.TraceLevel:
		priority = 7
	}
	return append([]byte(fmt.Sprintf("<%d>", priority)), line...), nil
}

func configureLogging(logger *log.Logger, output io.Writer) {
	logger.SetOutput(output)
	logger.SetFormatter(&journalFormatter{text: log.TextFormatter{DisableColors: true, FullTimestamp: true}})
	logger.SetLevel(log.InfoLevel)
	if buildVariant == "debug" {
		logger.SetLevel(log.DebugLevel)
	}
}
