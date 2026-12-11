package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestWorkflowTestJobsInstallReleaseUploadTools(t *testing.T) {
	for _, lane := range []struct{ file, job string }{
		{"build.yml", "build-and-test:"},
		{"offline.yml", "offline-tests:"},
		{"release-worker.yml", "build-and-test:"},
	} {
		t.Run(lane.file, func(t *testing.T) {
			src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows", lane.file)))
			commands := strings.Join(workflowRunBlocks(workflowJobBlock(t, src, lane.job)), "\n")
			firstTest := strings.Index(commands, "go test ")
			if firstTest < 0 {
				t.Fatal("job no longer runs Go tests")
			}
			installed := map[string]bool{}
			for _, match := range regexp.MustCompile(`(?m)^\s*apk add ([^\n]+)$`).FindAllStringSubmatch(commands[:firstTest], -1) {
				for _, word := range strings.Fields(match[1]) {
					installed[word] = true
				}
			}
			for _, tool := range []string{"bash", "curl", "jq"} {
				if !installed[tool] {
					t.Errorf("test job must install %s before Go tests; release-upload coverage otherwise silently skips", tool)
				}
			}
		})
	}
}

// Most Go test time is fsync in temporary directories. On the shared
// self-hosted runner that made whole packages exceed their timeout when its
// disk slowed down. A RAM-backed /tmp keeps the short socket-safe path; exec
// is required because go test runs its binaries from there.
func TestSelfHostedTestJobsKeepTempInRAM(t *testing.T) {
	tmpfs := regexp.MustCompile(`(?m)^\s*options:.*(?:^|\s)--tmpfs /tmp:([^\s]+)`)
	for _, lane := range []struct{ file, job string }{
		{"build.yml", "build-and-test:"},
		{"offline.yml", "offline-tests:"},
		{"release-worker.yml", "build-and-test:"},
	} {
		t.Run(lane.file, func(t *testing.T) {
			src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows", lane.file)))
			match := tmpfs.FindStringSubmatch(workflowJobBlock(t, src, lane.job))
			if match == nil {
				t.Fatal("test container must mount /tmp as tmpfs")
			}
			opts := map[string]bool{}
			for _, opt := range strings.Split(match[1], ",") {
				opts[opt] = true
			}
			for _, want := range []string{"rw", "exec", "nosuid", "size=4g"} {
				if !opts[want] {
					t.Errorf("tmpfs /tmp options %q lack %s", match[1], want)
				}
			}
			if opts["noexec"] {
				t.Error("tmpfs /tmp must allow go test to execute its binaries")
			}
		})
	}
}

// Go's default 10-minute package timeout is shorter than the reviewed CI
// budget. Every Go test command states its bound explicitly.
func TestWorkflowGoTestsStateTheirTimeout(t *testing.T) {
	commands := 0
	for _, rel := range allWorkflows {
		src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), rel)))
		for _, block := range workflowRunBlocks(src) {
			for _, line := range strings.Split(block, "\n") {
				if !strings.Contains(line, "go test ") {
					continue
				}
				commands++
				if !strings.Contains(line, "go test -timeout 20m ") {
					t.Errorf("%s: Go test command lacks -timeout 20m: %s", rel, strings.TrimSpace(line))
				}
			}
		}
	}
	if commands == 0 {
		t.Fatal("no workflow Go test commands found")
	}
}

func TestWorkflowJobsUsePinnedContainersAndCleanWorkspaces(t *testing.T) {
	lanes := []struct{ file, job string }{
		{"build.yml", "build-and-test:"},
		{"offline.yml", "offline-tests:"},
		{"release-worker.yml", "build-and-test:"},
		{"release-worker.yml", "publish:"},
	}
	image := regexp.MustCompile(`(?m)^\s*image: golang:1\.26\.12-alpine@sha256:[0-9a-f]{64}$`)
	for _, lane := range lanes {
		t.Run(lane.file+"/"+lane.job, func(t *testing.T) {
			src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows", lane.file)))
			body := workflowJobBlock(t, src, lane.job)
			if !image.MatchString(body) {
				t.Fatal("job must run in the reviewed Go toolchain container pinned by digest")
			}
			if !regexp.MustCompile(`(?m)^\s*options:.*(?:^|\s)--init(?:\s|$)`).MatchString(body) {
				t.Fatal("container must reap orphaned process-group test descendants with --init")
			}
			clean := strings.Index(body, "- name: Clean dedicated workspace")
			if clean < 0 {
				t.Fatal("persistent self-hosted workspace is not cleaned before use")
			}
			for _, firstUse := range []string{"git clone", "uses: actions/"} {
				if at := strings.Index(body, firstUse); at >= 0 && clean > at {
					t.Fatalf("workspace cleanup occurs after %q", firstUse)
				}
			}
		})
	}

	offline := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows", "offline.yml")))
	job := workflowJobBlock(t, offline, "offline-tests:")
	if strings.Contains(job, "--privileged") {
		t.Fatal("offline test container must not run privileged")
	}
	for _, capability := range []string{"--cap-add=SYS_ADMIN", "--cap-add=NET_ADMIN"} {
		if !strings.Contains(job, capability) {
			t.Errorf("offline network namespace lacks %s", capability)
		}
	}
}

func TestReleaseVerificationBlockExecutesFailClosed(t *testing.T) {
	names := []string{"scimux-darwin-amd64", "scimux-darwin-arm64", "scimux-linux-amd64", "scimux-linux-arm64"}
	cases := map[string]func(string, []string){
		"valid":              nil,
		"duplicate checksum": func(dir string, lines []string) { writeLines(t, dir, append(lines, lines[0])) },
		"bad hash": func(dir string, lines []string) {
			lines[0] = strings.Repeat("0", 64) + "  " + names[0]
			writeLines(t, dir, lines)
		},
		"bad name and path": func(dir string, lines []string) {
			lines[0] = strings.Fields(lines[0])[0] + "  ../outside"
			writeLines(t, dir, lines)
		},
		"wrong count":     func(dir string, lines []string) { writeLines(t, dir, lines[1:]) },
		"unexpected file": func(dir string, lines []string) { os.WriteFile(filepath.Join(dir, "extra"), []byte("x"), 0o600) },
		"symlink": func(dir string, lines []string) {
			os.Remove(filepath.Join(dir, names[0]))
			os.Symlink(names[1], filepath.Join(dir, names[0]))
		},
		"directory": func(dir string, lines []string) {
			os.Remove(filepath.Join(dir, names[0]))
			os.Mkdir(filepath.Join(dir, names[0]), 0o700)
		},
		"fifo": func(dir string, lines []string) {
			os.Remove(filepath.Join(dir, names[0]))
			if err := exec.Command("mkfifo", filepath.Join(dir, names[0])).Run(); err != nil {
				t.Fatal(err)
			}
		},
	}
	script := releaseVerifyScript(t)
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			handoff := filepath.Join(root, "handoff")
			os.Mkdir(handoff, 0o700)
			var lines []string
			for _, file := range names {
				body := []byte("synthetic-" + file)
				os.WriteFile(filepath.Join(handoff, file), body, 0o600)
				sum := sha256.Sum256(body)
				lines = append(lines, fmt.Sprintf("%x  %s", sum, file))
			}
			writeLines(t, handoff, lines)
			if mutate != nil {
				mutate(handoff, append([]string(nil), lines...))
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "-c", script)
			cmd.Dir = root
			err := cmd.Run()
			if ctx.Err() != nil {
				t.Fatal("verification blocked on untrusted input")
			}
			if (mutate == nil) != (err == nil) {
				t.Fatalf("verification result error=%v", err)
			}
		})
	}
}

func writeLines(t *testing.T, dir string, lines []string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func releaseVerifyScript(t *testing.T) string {
	t.Helper()
	src := mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows/release-worker.yml"))
	marker := "      - name: Verify closed inventory and exact digests"
	start := strings.Index(src, marker)
	if start < 0 {
		t.Fatal("verification step absent")
	}
	rest := src[start:]
	run := strings.Index(rest, "        run: |\n")
	if run < 0 {
		t.Fatal("verification run block absent")
	}
	rest = rest[run+len("        run: |\n"):]
	if end := strings.Index(rest, "      - name:"); end >= 0 {
		rest = rest[:end]
	}
	var lines []string
	for _, line := range strings.Split(rest, "\n") {
		lines = append(lines, strings.TrimPrefix(line, "          "))
	}
	return strings.Join(lines, "\n")
}

func TestReleaseUsesFreshCredentialedPublishJob(t *testing.T) {
	src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows/release-worker.yml")))
	build := workflowJobBlock(t, src, "build-and-test:")
	publish := workflowJobBlock(t, src, "publish:")

	if !strings.Contains(publish, "needs: build-and-test") {
		t.Error("publish job must depend on the completed build-and-test job")
	}
	for _, pin := range []string{
		"actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02",
		"actions/download-artifact@d3f86a106a0bac45b974a628896c90dbdf5c8093",
	} {
		if !strings.Contains(src, pin) {
			t.Errorf("release workflow does not use verified GitHub action pin %q", pin)
		}
	}
	if strings.Contains(build, "GITHUB_RELEASE_TOKEN") || strings.Contains(build, "contents: write") {
		t.Error("build-and-test job has a secret in reach")
	}
	if !strings.Contains(publish, "GITHUB_RELEASE_TOKEN: ${{ github.token }}") {
		t.Error("only the fresh publish job should receive the release token")
	}
	for _, forbidden := range []string{"go test", "go build", "govulncheck", "web/test/"} {
		if strings.Contains(publish, forbidden) {
			t.Errorf("publish job executes untrusted build/test code containing %q", forbidden)
		}
	}
	verify := strings.Index(publish, "sha256sum -c SHA256SUMS")
	secret := strings.Index(publish, "GITHUB_RELEASE_TOKEN: ${{ github.token }}")
	if verify < 0 || secret < 0 || verify > secret {
		t.Error("downloaded artifact must pass exact digest validation before the release token is exposed")
	}
}

func TestReleaseBindsSafeTagToExactCommit(t *testing.T) {
	src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows/release-worker.yml")))
	build := workflowJobBlock(t, src, "build-and-test:")
	for _, required := range []string{
		`grep -Eq '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'`,
		`refs/tags/$REF_NAME`,
		`git rev-parse "refs/tags/$REF_NAME^{commit}"`,
		`"$TAG_COMMIT" = "$COMMIT_SHA"`,
	} {
		if !strings.Contains(build, required) {
			t.Errorf("release build lacks tag/commit guard %q", required)
		}
	}
	if strings.Contains(src, "oauth2:") {
		t.Error("public source must be cloned anonymously, without a token in the URL")
	}
}

func TestReleaseArtifactInventoryIsClosed(t *testing.T) {
	src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows/release-worker.yml")))
	publish := workflowJobBlock(t, src, "publish:")
	for _, name := range []string{
		"SHA256SUMS",
		"scimux-linux-amd64",
		"scimux-linux-arm64",
		"scimux-darwin-amd64",
		"scimux-darwin-arm64",
	} {
		if !strings.Contains(publish, name) {
			t.Errorf("publish verification does not close over %s", name)
		}
	}
	for _, guard := range []string{"-type l", "non-regular release artifact", "unexpected release artifact", "invalid checksum manifest", "sha256sum -c SHA256SUMS"} {
		if !strings.Contains(publish, guard) {
			t.Errorf("publish verification lacks %q", guard)
		}
	}
}

func workflowJobBlock(t *testing.T, src, key string) string {
	t.Helper()
	needle := "  " + key
	start := strings.Index(src, needle)
	if start < 0 {
		t.Fatalf("workflow has no %s job", strings.TrimSuffix(key, ":"))
	}
	rest := src[start+len(needle):]
	lines := strings.Split(rest, "\n")
	for i := 1; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "    ") && strings.HasSuffix(strings.TrimSpace(line), ":") {
			return strings.Join(lines[:i], "\n")
		}
	}
	return rest
}

// Artifact actions are JavaScript programs. Each fresh Alpine job must install
// their runtime itself; packages installed in the build job do not reach publish.
func TestReleaseInstallsNodeBeforeArtifactActions(t *testing.T) {
	src := stripYAMLComments(mustReadFile(t, filepath.Join(repoRootFromTest(t), ".github/workflows", "release-worker.yml")))
	for _, lane := range []struct{ job, action string }{
		{"build-and-test:", "upload-artifact@"},
		{"publish:", "download-artifact@"},
	} {
		t.Run(lane.job, func(t *testing.T) {
			body := workflowJobBlock(t, src, lane.job)
			action := strings.Index(body, "uses: actions/"+lane.action)
			if action < 0 {
				t.Fatal("artifact action is missing")
			}
			installed := false
			for _, block := range workflowRunBlocks(body[:action]) {
				for _, line := range strings.Split(block, "\n") {
					fields := strings.Fields(line)
					if len(fields) < 3 || fields[0] != "apk" || fields[1] != "add" {
						continue
					}
					for _, pkg := range fields[2:] {
						if pkg == "nodejs" {
							installed = true
						}
					}
				}
			}
			if !installed {
				t.Fatal("fresh job must install nodejs before executing its artifact action")
			}
		})
	}
}
