package main

import (
	"bytes"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"
)

func TestConfigureLogging(t *testing.T) {
	var output bytes.Buffer
	logger := log.New()
	configureLogging(logger, &output)
	logger.Debug("debug event")
	logger.Info("info event")
	logger.Warn("warning event")
	logger.Error("error event")

	logs := output.String()
	for _, want := range []string{"<6>", "<4>", "<3>", "info event", "warning event", "error event"} {
		if !strings.Contains(logs, want) {
			t.Errorf("logs do not contain %q: %s", want, logs)
		}
	}
	if got := strings.Contains(logs, "<7>"); got != (buildVariant == "debug") {
		t.Errorf("debug log present = %t for %s build", got, buildVariant)
	}
}
