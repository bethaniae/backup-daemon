package crashlog

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestFormatIncludesTimestampPanicAndStack(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 11, 12, 0, time.UTC)
	got := string(Format("boom", now))
	if !strings.Contains(got, "[2026-12-15T10:11:12Z] panic: boom") {
		t.Errorf("formatted crash missing timestamp/panic: %s", got)
	}
	if !strings.Contains(got, "goroutine ") || !strings.Contains(got, "TestFormatIncludesTimestampPanicAndStack") {
		t.Errorf("formatted crash missing stack trace: %s", got)
	}
}

func TestGuardRecordsPanicInCrashLog(t *testing.T) {
	path := t.TempDir() + "/crash.log"
	ConfigurePath(path)
	defer ConfigurePath("")

	Guard(func() { panic("controlled background failure") })

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "panic: controlled background failure") {
		t.Errorf("crash log missing panic value:\n%s", text)
	}
	if !strings.Contains(text, "goroutine ") {
		t.Errorf("crash log missing stack:\n%s", text)
	}
	if !strings.HasPrefix(text, "[") {
		t.Errorf("crash log missing timestamp prefix:\n%s", text)
	}
}
