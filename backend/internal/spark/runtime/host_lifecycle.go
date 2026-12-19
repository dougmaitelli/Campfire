package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"campfire/internal/shared/model"
	"campfire/internal/shared/utils"
)

// LifecycleHost operates on the containers and images selected by Spark. A
// container may be addressed by its immutable ID when changing restart policy.
type LifecycleHost interface {
	SupportsSteamCMD() bool
	CreateGame(context.Context, GameContainerSpec) error
	RunInstaller(context.Context, InstallerContainerSpec) (string, error)
	StartContainer(context.Context, string) error
	StopContainer(context.Context, ContainerStop) error
	RemoveContainer(ctx context.Context, nameOrID string, force bool) error
	ContainerStatus(context.Context, string) (string, error)
	RestartPolicy(ctx context.Context, name string) (containerID, policy string, err error)
	SetRestartPolicy(ctx context.Context, containerID, policy string) error
	PullImage(ctx context.Context, image string, progress io.Writer) error
	PublicSteamBuild(ctx context.Context, app uint32) (uint64, error)
}

// GameContainerSpec describes the accepted deployment and its prepared launch environment.
type GameContainerSpec struct {
	Deployment                                   model.Deployment
	ImageID                                      string
	Volume, SeccompProfile, IntegrationDirectory string
	Startup                                      string
	Environment                                  map[string]string
}

// InstallerContainerSpec identifies the installer image and prepared game volume.
type InstallerContainerSpec struct {
	Deployment                    model.Deployment
	Volume, SeccompProfile, Image string
}

// ContainerStop targets the installer even when interrupted during preparation,
// before a container ID exists. An empty signal uses the image's default.
type ContainerStop struct {
	ServerID       string
	Installer      bool
	Signal         string
	TimeoutSeconds int
}

// Name returns the game or installer container targeted by this stop request.
func (s ContainerStop) Name() string {
	name := container(s.ServerID)
	if s.Installer {
		return name + "-install"
	}

	return name
}

func (h dockerHost) CreateGame(ctx context.Context, spec GameContainerSpec) error {
	d := spec.Deployment
	memory := strconv.FormatInt(d.Configuration.MemoryMB, 10) + "m"

	args := []string{"create", "--pull=never", "--name", container(d.ServerID), "--label", "campfire.server=" + d.ServerID,
		"--interactive", "--init", "--user", d.Ember.User,
		"--memory", memory, "--memory-swap", memory, "--cpus", strconv.FormatFloat(d.Configuration.CPULimit, 'f', -1, 64),
		"--pids-limit", "512", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--restart", string(d.Configuration.RestartPolicy.Effective()),
		"--log-driver", "local", "--log-opt", "max-size=10m", "--log-opt", "max-file=3",
		"--mount", "type=bind,source=" + spec.Volume + ",target=" + d.Ember.WorkDir, "--workdir", d.Ember.WorkDir}
	if spec.IntegrationDirectory != "" {
		args = append(args, "--mount", "type=bind,source="+spec.IntegrationDirectory+",target=/run/campfire-game,readonly")
	}
	// Hide baked-in root-owned files with a fresh writable mount, bounded independently of disk.
	args = append(args, "--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=100m,mode=1777")
	args = appendEnvironment(args, spec.Environment)
	args = append(args, "--security-opt", "seccomp="+spec.SeccompProfile)

	for _, port := range d.Configuration.Ports {
		ip := port.BindIP
		if strings.Contains(ip, ":") {
			ip = "[" + ip + "]"
		}

		args = append(args, "--publish", fmt.Sprintf("%s:%d:%d/%s", ip, port.HostPort, port.ContainerPort, port.Protocol))
	}

	args = append(args, spec.ImageID)
	if d.Ember.StartupMode != model.StartupImage && spec.Startup != "" {
		shell := d.Ember.StartupShell
		if shell == "" {
			shell = "sh"
		}

		args = append(args, shell, "-c", spec.Startup)
	}

	_, err := h.Run(ctx, nil, args...)

	return err
}

func appendEnvironment(args []string, env map[string]string) []string {
	for key, value := range env {
		args = append(args, "--env", key+"="+value)
	}

	return args
}

func (h dockerHost) RunInstaller(ctx context.Context, spec InstallerContainerSpec) (string, error) {
	d := spec.Deployment
	args := []string{"run", "--name", container(d.ServerID) + "-install", "--label", "campfire.server=" + d.ServerID,
		"--memory", strconv.FormatInt(d.Configuration.MemoryMB, 10) + "m", "--cpus", strconv.FormatFloat(d.Configuration.CPULimit, 'f', -1, 64),
		"--pids-limit", "128", "--security-opt", "no-new-privileges", "--cap-drop", "ALL", "--cap-add", "CHOWN", "--cap-add", "DAC_OVERRIDE", "--cap-add", "FOWNER",
		"--mount", "type=bind,source=" + spec.Volume + ",target=/mnt/server", "--workdir", "/mnt/server", "--security-opt", "seccomp=" + spec.SeccompProfile}
	// Never expose game variables as environment or executable text to SteamCMD.
	i := d.Ember.Installer
	if i.IsSteamCMD() {
		args = append(args, spec.Image, strconv.FormatUint(uint64(i.AppID), 10))
		if i.Platform == "windows" {
			args = append(args, "windows")
		}

		return h.Run(ctx, nil, args...)
	}

	args = append(args, "--entrypoint", i.Entrypoint, "-i", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "SYS_CHROOT")
	args = appendEnvironment(args, environment(d))
	args = append(args, spec.Image, "-e", "-s")

	return h.Run(ctx, strings.NewReader(utils.NormalizeCRLF(i.Script)), args...)
}

func (h dockerHost) StartContainer(ctx context.Context, name string) error {
	out, err := h.Run(ctx, nil, "start", name)
	return classifyContainerError(out, err)
}

func (h dockerHost) StopContainer(ctx context.Context, stop ContainerStop) error {
	args := []string{"stop", "--time", strconv.Itoa(stop.TimeoutSeconds)}
	if stop.Signal != "" {
		args = append(args, "--signal", stop.Signal)
	}

	out, err := h.Run(ctx, nil, append(args, stop.Name())...)

	return classifyContainerError(out, err)
}

func (h dockerHost) RemoveContainer(ctx context.Context, key string, force bool) error {
	args := []string{"rm"}
	if force {
		args = append(args, "--force")
	}

	out, err := h.Run(ctx, nil, append(args, key)...)

	return classifyContainerError(out, err)
}

func (h dockerHost) ContainerStatus(ctx context.Context, key string) (string, error) {
	out, err := h.Run(ctx, nil, "inspect", "--format", "{{.State.Status}}", key)
	if err != nil {
		return "", classifyContainerError(out, err)
	}

	return strings.TrimSpace(out), nil
}

const inspectStopPolicy = `{{.Id}} {{.HostConfig.RestartPolicy.Name}}{{if .HostConfig.RestartPolicy.MaximumRetryCount}}:{{.HostConfig.RestartPolicy.MaximumRetryCount}}{{end}}`

func (h dockerHost) RestartPolicy(ctx context.Context, name string) (string, string, error) {
	out, err := h.Run(ctx, nil, "inspect", "--format", inspectStopPolicy, name)
	if err != nil {
		return "", "", classifyContainerError(out, err)
	}

	fields := strings.Fields(out)
	if len(fields) != 2 {
		return "", "", errors.New("could not determine the active container restart policy")
	}

	return fields[0], fields[1], nil
}

func (h dockerHost) SetRestartPolicy(ctx context.Context, key, policy string) error {
	out, err := h.Run(ctx, nil, "update", "--restart", policy, key)
	return classifyContainerError(out, err)
}

func (h dockerHost) PullImage(ctx context.Context, image string, progress io.Writer) error {
	if docker, ok := h.Executor.(interface {
		runTo(context.Context, io.Reader, io.Writer, ...string) error
	}); ok {
		return docker.runTo(ctx, nil, progress, "pull", image)
	}

	out, err := h.Run(ctx, nil, "pull", image)
	_, _ = io.WriteString(progress, out)

	return err
}
