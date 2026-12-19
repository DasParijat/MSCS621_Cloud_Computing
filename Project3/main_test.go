package main_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestCLIRejectsStructuredSearch(t *testing.T) {
	cmd := exec.Command("go", "run", ".", "-topic", "cloud computing", "-days", "0", "-articles", "1")
	cmd.Dir = "."
	cmd.Env = append(os.Environ(), "NEWSAPI_API_KEY=dummy")

	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected structured input to fail, but command succeeded: %s", output)
	}
	if !strings.Contains(string(output), "flag provided but not defined: -topic") {
		t.Fatalf("expected unsupported flag error, got: %s", output)
	}
}
