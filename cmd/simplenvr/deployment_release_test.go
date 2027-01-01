package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestDeploymentComposeRelease(t *testing.T) {
	raw, err := os.ReadFile("docs/compose/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var images, graces int
	for _, line := range strings.Split(string(raw), "\n") {
		active, _, _ := strings.Cut(line, "#")
		key, value, ok := strings.Cut(strings.TrimSpace(active), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "image":
			images++
			if value != "ghcr.io/mouldybread/simplenvr:latest" {
				t.Errorf("expected stable latest image, got %q", value)
			}
		case "stop_grace_period":
			graces++
			if d, err := time.ParseDuration(value); err != nil || d < 75*time.Second {
				t.Errorf("shutdown grace too short: %q", value)
			}
		}
	}
	if images != 1 || graces != 1 {
		t.Fatalf("expected one image and grace period, got %d and %d", images, graces)
	}
}

func TestDeploymentReleasePromotion(t *testing.T) {
	raw, err := os.ReadFile(".github/workflows/docker-publish.yml")
	if err != nil {
		t.Fatal(err)
	}
	build, promote, ok := strings.Cut(string(raw), "\n  move-latest:")
	if !ok || !strings.Contains(build, "flavor: |\n            latest=false\n") || strings.Contains(build, ":latest") {
		t.Fatal("only move-latest may promote a release")
	}
	_, script, ok := strings.Cut(promote, "\n        run: |\n")
	if !ok {
		t.Fatal("review the release promotion step")
	}
	// Exercise the actual workflow decision with no inherited environment or
	// external commands. GitHub's Latest response, not tag spelling, is decisive.
	const mocks = `
gh() {
 [[ "$*" == "api repos/Example/App/releases/latest --jq .tag_name" ]] || return 1
 echo "$STABLE"
}
docker() { echo "$*"; }
`
	for _, tc := range []struct {
		name, tag, stable string
		move              bool
	}{
		{"stable", "v1.0.0", "v1.0.0", true},
		{"prerelease", "v1.1.0", "v1.0.0", false},
		{"older", "v0.9.0", "v1.0.0", false},
		{"promoted", "v1.1.0", "v1.1.0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("/bin/bash", "-eu", "-c", mocks+script)
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"PATH=" + cmd.Dir, "REPO=Example/App", "TAG=" + tc.tag, "STABLE=" + tc.stable}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("workflow: %v: %s", err, out)
			}
			want := "buildx imagetools create --tag ghcr.io/example/app:latest ghcr.io/example/app:" + tc.tag
			if tc.move && strings.TrimSpace(string(out)) != want || !tc.move && strings.Contains(string(out), "buildx") {
				t.Fatalf("unexpected promotion output: %s", out)
			}
		})
	}
}
