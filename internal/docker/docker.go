// Package docker runs the docker CLI, and manages the container each agent lives in.
package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AgentHome is the agent user's home directory, which lives on a volume.
const AgentHome = "/home/agent"

// secretsDir is a tmpfs, so files there never reach a disk.
const secretsDir = "/run/claudia"

// ContainerName is the name of an agent's container and of its volume.
func ContainerName(agentID int64) string {
	return "claudia-agent-" + strconv.FormatInt(agentID, 10)
}

// Output runs a command and returns its trimmed stdout. A failure carries its stderr.
func Output(cmd *exec.Cmd) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func run(ctx context.Context, args ...string) (string, error) {
	return Output(exec.CommandContext(ctx, "docker", args...))
}

// Exec prepares a command in an agent's container, in dir unless that's empty. Values in
// env go through the docker client's environment, so they never appear on a command line,
// where `ps` on the host would show them.
func Exec(ctx context.Context, agentID int64, dir string, env map[string]string, argv ...string) *exec.Cmd {
	args := []string{"exec", "-i"}
	if dir != "" {
		args = append(args, "-w", dir)
	}
	procEnv := os.Environ()
	for k, v := range env {
		args = append(args, "-e", k)
		procEnv = append(procEnv, k+"="+v)
	}
	args = append(args, ContainerName(agentID))
	cmd := exec.CommandContext(ctx, "docker", append(args, argv...)...)
	cmd.Env = procEnv
	return cmd
}

// Terminal prepares a client for the agent's tmux session, for use on a pty. The session
// outlives the client.
func Terminal(agentID int64) *exec.Cmd {
	return exec.Command("docker", "exec", "-it", "-e", "TERM=xterm-256color", ContainerName(agentID), "tmux", "-u", "new", "-A", "-D", "-s", "main")
}

// Screen returns what the agent's terminal shows, with wrapped lines joined. It fails
// until the terminal has been opened.
func Screen(ctx context.Context, agentID int64) (string, error) {
	return Output(Exec(ctx, agentID, "", nil, "tmux", "capture-pane", "-p", "-J", "-t", "main"))
}

// WriteSecrets puts files on the container's tmpfs, readable only by the agent. It returns
// each one's path under the same name.
func WriteSecrets(ctx context.Context, agentID int64, files map[string]string) (map[string]string, error) {
	paths := map[string]string{}
	for name, content := range files {
		path := secretsDir + "/" + name
		cmd := Exec(ctx, agentID, "", nil, "sh", "-c", `umask 077; cat > "$1"`, "--", path)
		cmd.Stdin = strings.NewReader(content)
		if _, err := Output(cmd); err != nil {
			return nil, fmt.Errorf("writing %s: %w", name, err)
		}
		paths[name] = path
	}
	return paths, nil
}

// pidFile holds the process ID of the agent's current run.
const pidFile = "/tmp/run.pid"

// Run prepares a command that Signal can reach, and that stops after limit. timeout
// forwards signals and enforces the wall-clock limit, the only real ceiling for a CLI
// that reports nothing until a turn ends. It exits with TimedOut if that's reached.
func Run(ctx context.Context, agentID int64, dir string, env map[string]string, limit time.Duration, argv ...string) *exec.Cmd {
	script := `echo $$ >` + pidFile + `; exec timeout -s INT -k 60 "$0" "$@"`
	seconds := strconv.Itoa(int(limit.Seconds()))
	return Exec(ctx, agentID, dir, env, append([]string{"sh", "-c", script, seconds}, argv...)...)
}

// Exit codes of a command prepared by Run.
const (
	TimedOut = 124 // hit its limit
	Killed   = 137 // killed, which timeout does to a process that ignores its limit
)

// Signal signals an agent's run through its pid file, by way of a new exec. Killing
// the docker exec client isn't enough: the process keeps running and spending.
func Signal(agentID int64, signal string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := Output(Exec(ctx, agentID, "", nil, "sh", "-c", `kill -"$1" "$(cat `+pidFile+`)"`, "--", signal))
	return err
}

// Restart restarts an agent's container, which ends everything running in it.
func Restart(ctx context.Context, agentID int64) error {
	_, err := run(ctx, "restart", ContainerName(agentID))
	return err
}

// Remove deletes an agent's container and its volume.
func Remove(ctx context.Context, agentID int64) error {
	name := ContainerName(agentID)
	if _, err := run(ctx, "rm", "-f", name); err != nil && !strings.Contains(err.Error(), "No such container") {
		return err
	}
	if _, err := run(ctx, "volume", "rm", name); err != nil && !strings.Contains(err.Error(), "no such volume") {
		return err
	}
	return nil
}

// Stats is one agent container's current load, as docker words it.
type Stats struct {
	Name string `json:"name"`
	CPU  string `json:"cpu"`
	Mem  string `json:"mem"`
}

var agentNameRe = regexp.MustCompile(`^claudia-agent-\d+$`)

// AgentStats measures every running agent container.
func AgentStats(ctx context.Context) ([]Stats, error) {
	out, err := run(ctx, "stats", "--no-stream", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	list := []Stats{}
	for line := range strings.SplitSeq(out, "\n") {
		var row struct{ Name, CPUPerc, MemUsage string }
		if json.Unmarshal([]byte(line), &row) == nil && agentNameRe.MatchString(row.Name) {
			list = append(list, Stats{Name: row.Name, CPU: row.CPUPerc, Mem: row.MemUsage})
		}
	}
	return list, nil
}

// Agents starts agent containers, all from one image and with the same limits.
type Agents struct {
	Image   string
	Network string
	Memory  string
	CPUs    string

	mu sync.Mutex
}

// Ensure starts the agent's container if needed, and recreates it if
// the image changed. The home directory lives on a volume, so sessions and
// sign-ins survive that. No secrets are set here: they would show up in docker
// inspect. They go on each exec instead.
func (a *Agents) Ensure(ctx context.Context, agentID int64) error {
	// ponytail: one lock for all agents, so a run and a terminal opening together can't
	// both create the container. Starting one takes under a second, so this holds up
	// little until agents start in large batches. Per-agent locks would fix that.
	a.mu.Lock()
	defer a.mu.Unlock()
	want, err := run(ctx, "image", "inspect", "--format", "{{.Id}}", a.Image)
	if err != nil {
		return fmt.Errorf("agent image %s: %w", a.Image, err)
	}
	name := ContainerName(agentID)
	if state, err := run(ctx, "inspect", "--format", "{{.State.Running}} {{.Image}}", name); err == nil {
		running, image, _ := strings.Cut(state, " ")
		switch {
		case image != want:
			if _, err := run(ctx, "rm", "-f", name); err != nil {
				return err
			}
		case running == "true":
			return nil
		default:
			_, err := run(ctx, "start", name)
			return err
		}
	}
	_, err = run(ctx, "run", "-d", "--name", name,
		"--label", "claudia.agent="+strconv.FormatInt(agentID, 10),
		"--init", "--restart", "unless-stopped", // an agent can kill its own main process
		"--user", "agent", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--pids-limit", "4096", "--memory", a.Memory, "--cpus", a.CPUs,
		"--network", a.Network,
		"--mount", "type=volume,src="+name+",dst="+AgentHome,
		"--tmpfs", secretsDir+":rw,noexec,nosuid,size=1m,uid=1001,gid=1001,mode=0700",
		a.Image)
	return err
}
