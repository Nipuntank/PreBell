// Package importrun starts the Python import parser for an import_job.
// Local dev runs `uv run prebelljobs import_parse --job-id N` as a subprocess; production will trigger the
// GitHub Actions import workflow (workflow_dispatch). Both sit behind Runner.
package importrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Runner interface {
	// Run parses the uploaded file of jobID and leaves import_job in preview_ready or failed.
	// password (CAS only) must never be logged, stored or put on argv.
	Run(ctx context.Context, jobID int64, password string) error
	// Sync reports whether Run blocks until the parser is done (local) or only queues it (GitHub).
	Sync() bool
}

// Local runs the parser as a child process from the jobs/ directory.
type Local struct {
	JobsDir string // e.g. ../jobs
	VarDir  string // absolute path of var/ (uploads live in var/uploads)
}

func (l Local) Sync() bool { return true }

func (l Local) Run(ctx context.Context, jobID int64, password string) error {
	cmd := exec.CommandContext(ctx, "uv", "run", "--quiet", "prebelljobs", "import_parse", "--job-id", strconv.FormatInt(jobID, 10))
	cmd.Dir = l.JobsDir
	env := make([]string, 0, len(os.Environ())+2)
	for _, e := range os.Environ() {
		// don't leak the API's own secrets or a stale password into the child
		if strings.HasPrefix(e, "CAS_PASSWORD=") || strings.HasPrefix(e, "TOKEN_ENC_KEY=") || strings.HasPrefix(e, "ANGEL_") {
			continue
		}
		env = append(env, e)
	}
	if l.VarDir != "" {
		env = append(env, "VAR_DIR="+l.VarDir)
	}
	if password != "" {
		env = append(env, "CAS_PASSWORD="+password) // env, never argv (argv is visible in ps)
	}
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stdout = nil
	cmd.Stderr = &tail{buf: &stderr, max: 4096}
	if err := cmd.Run(); err != nil {
		// The job records a user-safe error on import_job itself; return only the exit status here.
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("import parser exited with code %d", ee.ExitCode())
		}
		return fmt.Errorf("import parser: %w", err)
	}
	return nil
}

// tail keeps only the last max bytes (diagnostics without unbounded memory).
type tail struct {
	buf *bytes.Buffer
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if t.buf.Len() > t.max {
		b := t.buf.Bytes()[t.buf.Len()-t.max:]
		nb := append([]byte(nil), b...)
		t.buf.Reset()
		t.buf.Write(nb)
	}
	return len(p), nil
}

// GitHub triggers .github/workflows/<Workflow> with input job_id (production path, not wired yet).
// workflow_dispatch inputs are visible in the Actions UI, so a CAS password cannot be sent this way:
// in production the parser must receive it through a short-lived encrypted handoff (open question).
type GitHub struct {
	Repo     string // owner/name
	Workflow string // e.g. import.yml
	Ref      string // e.g. main
	Token    string
	HTTP     *http.Client
}

var ErrPasswordNotSupported = errors.New("password-protected CAS imports are not supported by the GitHub runner yet")

func (g GitHub) Sync() bool { return false }

func (g GitHub) Run(ctx context.Context, jobID int64, password string) error {
	if g.Repo == "" || g.Token == "" {
		return errors.New("GitHub import runner is not configured (IMPORT_GITHUB_REPO / IMPORT_GITHUB_TOKEN)")
	}
	if password != "" {
		return ErrPasswordNotSupported
	}
	body, _ := json.Marshal(map[string]any{"ref": g.Ref, "inputs": map[string]string{"job_id": strconv.FormatInt(jobID, 10)}})
	url := fmt.Sprintf("https://api.github.com/repos/%s/actions/workflows/%s/dispatches", g.Repo, g.Workflow)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	hc := g.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("workflow_dispatch: HTTP %d", resp.StatusCode)
	}
	return nil
}

// FromEnv picks the runner: IMPORT_RUNNER=github → GitHub, otherwise Local using the repo layout.
func FromEnv(varDir string) Runner {
	if os.Getenv("IMPORT_RUNNER") == "github" {
		return GitHub{Repo: os.Getenv("IMPORT_GITHUB_REPO"), Workflow: envOr("IMPORT_GITHUB_WORKFLOW", "import.yml"),
			Ref: envOr("IMPORT_GITHUB_REF", "main"), Token: os.Getenv("IMPORT_GITHUB_TOKEN")}
	}
	return Local{JobsDir: JobsDir(), VarDir: varDir}
}

// JobsDir is the absolute path of the Python jobs project (JOBS_DIR, default ../jobs from api/), where
// `uv run prebelljobs ...` is run. The evening chain (internal/evening) uses it too.
func JobsDir() string {
	jobs := envOr("JOBS_DIR", "../jobs")
	if abs, err := filepath.Abs(jobs); err == nil {
		jobs = abs
	}
	return jobs
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
