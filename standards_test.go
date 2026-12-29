package progress

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var standards = flag.Bool("standards", false, "require the offline maintainer scanner")

// Stage the bytes we hashed so replacing the input cannot change the command.
func stageScanner(dir, source string) (string, error) {
	const version = "v0.6.0"
	hashes := map[string]string{
		"windows/amd64": "1ae0ac48c55a39cfecf06e30ffd5173f1213d97a076b9aed33e6bed1ece44318",
		"linux/amd64":   "0858a002ea62cc0e3f39db092623966cbc65bb15e22c959ea0d9cce57ba66df5",
	}
	if !filepath.IsAbs(source) {
		return "", fmt.Errorf("GO_STANDARDS must be an absolute path")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return "", err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != hashes[runtime.GOOS+"/"+runtime.GOARCH] {
		return "", fmt.Errorf("expected go-standards %s for %s/%s", version, runtime.GOOS, runtime.GOARCH)
	}
	path := filepath.Join(dir, "go-standards.exe")
	return path, os.WriteFile(path, data, 0500)
}

func TestScannerRejectsInvalidTools(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "invalid")
	if _, err := stageScanner(dir, path); err == nil {
		t.Fatal("accepted missing tool")
	}
	writeFixture(t, path, "wrong tool")
	if _, err := stageScanner(dir, path); err == nil {
		t.Fatal("accepted wrong digest")
	}
}

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

// Only Go sources participate. Keep the private comparison independent of
// sibling checkout versions and avoid copying repository metadata or secrets.
func stageSources(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && entry.Name() == ".git" {
			return filepath.SkipDir
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		writeFixture(t, filepath.Join(dst, rel), string(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestStandards(t *testing.T) {
	if !*standards {
		t.Skip("maintainer gate requires -standards")
	}
	tool, err := stageScanner(t.TempDir(), os.Getenv("GO_STANDARDS"))
	if err != nil {
		t.Fatal(err)
	}
	// Pin the inventory alongside the tool and query only the verified bytes.
	inventory, err := os.ReadFile(filepath.Join(filepath.Dir(os.Getenv("GO_STANDARDS")), "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(inventory)) != "f7d5ebdc1695c022e3cda1079fd5e54e0b8c47249aff21b20edfc1e9573d71e0" {
		t.Fatal("go-standards registry checksum mismatch")
	}
	registry := filepath.Join(t.TempDir(), "registry.json")
	if err := os.WriteFile(registry, inventory, 0600); err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{
		"github.com/marcuoli/go-progress",
		"github.com/marcuoli/go-textoutput/display",
		"github.com/marcuoli/go-textoutput/table",
	} {
		if err := exec.CommandContext(t.Context(), tool, "-registry", registry, "-owner", pkg).Run(); err != nil {
			t.Fatalf("cannot verify ownership of %s: %v", pkg, err)
		}
	}
	t.Run("unused", func(t *testing.T) {
		// Run separately from the syntax scan because this loads the selected module.
		runner, tools := os.Getenv("GO_STANDARDS_RUNNER"), os.Getenv("GO_STANDARDS_TOOLS")
		if !filepath.IsAbs(runner) || !filepath.IsAbs(tools) {
			t.Fatal("set absolute GO_STANDARDS_RUNNER and GO_STANDARDS_TOOLS paths")
		}
		python := "python3"
		if runtime.GOOS == "windows" {
			python = "python"
		}
		check := exec.CommandContext(t.Context(), python, "-I", "-B", runner,
			"--root", ".", "--cli", tool, "--registry", registry, "--tools", tools)
		out, err := check.CombinedOutput()
		t.Logf("unused-code gate: %s", out)
		if err != nil {
			t.Fatalf("unused-code gate failed: %v", err)
		}
	})
	scan := func(root, policy string, want int, markers ...string) {
		t.Helper()
		cmd := exec.Command(tool, "-root", root, "-policy", policy)
		out, err := cmd.CombinedOutput()
		t.Logf("%s: %s", policy, out)
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("expected exit %d, got %v", want, err)
		}
		for _, marker := range markers {
			if !strings.Contains(string(out), marker) {
				t.Errorf("missing %q", marker)
			}
		}
	}
	const local = ".go-standards.json"
	const workspace = ".go-standards-workspace.json"
	scan(".", local, 0)
	// Resolve the consumer's selected module without fetching or using a replace.
	cmd := exec.Command("go", "list", "-mod=readonly", "-m", "-f", "{{if not .Replace}}{{.Dir}}{{end}}", "github.com/marcuoli/go-textoutput")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	sdk := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsAbs(sdk) {
		t.Fatalf("need cached go-textoutput module: %s (%v)", out, err)
	}
	root := t.TempDir()
	stageSources(t, ".", filepath.Join(root, "progress"))
	stageSources(t, sdk, filepath.Join(root, "textoutput"))
	scan(root, workspace, 0)

	t.Run("fixtures", func(t *testing.T) {
		dir := t.TempDir()
		policy := filepath.Join(dir, "policy.json")
		writeFixture(t, policy, `{"rules":[{"id":"reuse","kind":"reuse-candidate"}]}`)
		scan(dir, policy, 2)
		const body = "(n int) int { n++; n *= 2; return n }"
		writeFixture(t, filepath.Join(dir, "progress", "a.go"), "package progress\nfunc Clone"+body)
		scan(dir, policy, 0)
		writeFixture(t, filepath.Join(dir, "textoutput/display/b.go"), "package display\nfunc TargetLabel"+body)
		scan(dir, policy, 0, "advisory:", "[reuse]")
		writeFixture(t, filepath.Join(dir, "textoutput/table/c.go"), "package table\nfunc WriteSpaceTable(n int) int {return n}")
		scan(dir, workspace, 1, "[projects]", "[labels]")
		writeFixture(t, filepath.Join(dir, "go.mod"), "module github.com/marcuoli/go-progress\n")
		writeFixture(t, filepath.Join(dir, "internal/fill/f.go"), "package fill\nimport _ \"github.com/marcuoli/go-progress/panel\"")
		writeFixture(t, filepath.Join(dir, "examples/demo.go"), "package main\nimport _ \"github.com/marcuoli/go-progress/internal/fill\"")
		writeFixture(t, filepath.Join(dir, "panel/p.go"), "package panel\nimport _ \"github.com/marcuoli/go-progress/internal/fill\"")
		scan(dir, local, 1, "[duplicate]", "[layers]", "[demo-api]", "[panel-api]", "[fill-deps]")
	})
}
