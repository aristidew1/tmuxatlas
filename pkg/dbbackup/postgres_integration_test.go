//go:build dbintegration

package dbbackup

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Run against a real PostgreSQL started by the test through the docker CLI:
//
//	go test -tags dbintegration -run TestPostgresRestoreAgainstARealServer ./pkg/dbbackup
//
// TMUXATLAS_TEST_PG_IMAGE picks the image (postgres:17-alpine by default).

type cliDocker struct{}

func (cliDocker) Problem() string                               { return "" }
func (cliDocker) Running(context.Context) ([]Container, error)  { return nil, nil }
func (cliDocker) Env(context.Context, string) ([]string, error) { return nil, nil }
func (cliDocker) Exec(ctx context.Context, id string, spec ExecSpec) (int, error) {
	args := []string{"exec", "-i"}
	for _, entry := range spec.Env {
		args = append(args, "-e", entry)
	}
	cmd := exec.CommandContext(ctx, "docker", append(append(args, id), spec.Cmd...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = spec.Stdin, spec.Stdout, spec.Stderr
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode(), nil
	}
	return 0, err
}

func TestPostgresRestoreAgainstARealServer(t *testing.T) {
	image := os.Getenv("TMUXATLAS_TEST_PG_IMAGE")
	if image == "" {
		image = "postgres:17-alpine"
	}
	name := "tmuxatlas-dbtest-" + strings.ToLower(randomTestSuffix())
	env := []string{"POSTGRES_USER=app", "POSTGRES_PASSWORD=test-only", "POSTGRES_DB=appdb"}
	run := exec.Command("docker", "run", "-d", "--rm", "--network", "none", "--name", name,
		"-e", env[0], "-e", env[1], "-e", env[2], image)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("docker run: %v %s", err, out)
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })

	docker := cliDocker{}
	ctx := context.Background()
	sql := func(query string) string {
		t.Helper()
		var out bytes.Buffer
		if code, err := docker.Exec(ctx, name, ExecSpec{Cmd: []string{"psql", "-U", "app", "-d", "appdb", "-Atqc", query}, Stdout: &out, Stderr: &out}); err != nil || code != 0 {
			t.Fatalf("%s: %v %d %s", query, err, code, out.String())
		}
		return strings.TrimSpace(out.String())
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		if code, _ := docker.Exec(ctx, name, ExecSpec{Cmd: []string{"psql", "-U", "app", "-d", "appdb", "-Atqc", "select 1"}}); code == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("PostgreSQL did not start")
		}
		time.Sleep(500 * time.Millisecond)
	}
	sql("create table t(v int); insert into t values (1)")

	// The dump, as the backup takes it.
	dumps, err := dumpCommands(Postgres, env)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dump.sql.gz")
	file, _ := os.Create(path)
	gz := gzip.NewWriter(file)
	if code, err := docker.Exec(ctx, name, ExecSpec{Cmd: dumps[0].argv, Env: dumps[0].env, Stdout: gz, Stderr: os.Stderr}); err != nil || code != 0 {
		t.Fatalf("dump: %v %d", err, code)
	}
	gz.Close()
	file.Close()

	m := &Manager{docker: docker, opts: Options{RestoreTimeout: 2 * time.Minute}}
	restores, err := restoreCommands(Postgres, env)
	if err != nil {
		t.Fatal(err)
	}

	// Nominal: the connecting role is in the dump and the data comes back.
	sql("update t set v = 2")
	if problem := m.checkOpenConnections(ctx, name, Postgres, env); problem != "" {
		t.Fatalf("connection check with nothing open: %s", problem)
	}
	if code, output, _, problem, _ := m.runClient(ctx, name, restores[0], path); problem != "" {
		t.Fatalf("nominal restore failed (code %d): %s\n%s", code, problem, output)
	}
	if got := sql("select v from t"); got != "1" {
		t.Fatalf("after the restore v = %s, want 1", got)
	}

	// A connection still open on the target: the restore must fail and say so.
	sql("update t set v = 2")
	hold := exec.Command("docker", "exec", name, "psql", "-U", "app", "-d", "appdb", "-c", "select pg_sleep(30)")
	if err := hold.Start(); err != nil {
		t.Fatal(err)
	}
	defer hold.Process.Kill()
	for sql("select count(*) from pg_stat_activity where datname = 'appdb' and pid <> pg_backend_pid()") == "0" {
		time.Sleep(100 * time.Millisecond)
	}
	if problem := m.checkOpenConnections(ctx, name, Postgres, env); !strings.Contains(problem, "1 connexion(s) encore ouverte(s) sur appdb") {
		t.Errorf("connection check: %q", problem)
	}
	// A connection opened after the check: psql still stops at the error.
	code, output, _, problem, _ := m.runClient(ctx, name, restores[0], path)
	if problem == "" || code == 0 {
		t.Fatalf("restore with an open connection reported a success: code %d\n%s", code, output)
	}
	if !strings.Contains(problem, "connexion est encore ouverte") {
		t.Errorf("problem does not explain the open connection: %s", problem)
	}
	if got := sql("select v from t"); got != "2" {
		t.Errorf("v = %s after the failed restore, want 2 (unchanged)", got)
	}
}

func randomTestSuffix() string { return strconv.FormatInt(time.Now().UnixNano(), 36) }
