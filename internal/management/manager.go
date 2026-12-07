package management

import (
	"context"
	"io"
)

// ServerManager is the interface for managing a Minecraft server process,
// whether via a GNU screen session or a container runtime.
type ServerManager interface {
	// IsRunning reports whether the managed server process is active.
	IsRunning(ctx context.Context) bool

	// SendCommand sends a console command to the running server.
	SendCommand(ctx context.Context, cmd string) error

	// Launch starts the server. Each implementation owns its own startup
	// details (screen session + start script, podman start, etc.).
	Launch(ctx context.Context) error

	// Stop performs a manager-level stop (e.g. screen "stop" command,
	// podman stop). Used as a fallback when SendCommand is unavailable.
	Stop(ctx context.Context) error

	// Session returns the session or container name.
	Session() string
}

// WorldExporter is an optional interface for a ServerManager whose worlds are
// not in the server directory, such as a container that keeps them in a
// volume. Backup archives what it exports instead of looking on disk.
type WorldExporter interface {
	// ExportWorlds writes every world the server has to w as an
	// uncompressed tar stream.
	ExportWorlds(ctx context.Context, w io.Writer) error
}

// HealthChecker is an optional interface that a ServerManager may implement
// to expose health and resource-usage information. This decouples the CLI
// from any concrete backend — any future manager that supports health
// reporting simply implements these two methods.
type HealthChecker interface {
	// Health returns a human-readable health status (e.g. "healthy", "unhealthy").
	Health(ctx context.Context) string

	// Stats returns a formatted resource-usage string.
	Stats(ctx context.Context) (string, error)
}
