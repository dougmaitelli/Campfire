package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"campfire/internal/campfire/plugins"
	pluginruntime "campfire/internal/campfire/plugins/runtime"
)

func checkPlugin(ctx context.Context, args []string, out io.Writer) error {
	const usage = "usage: campfire check-plugin FILE.campfire-plugin"

	if len(args) != 1 {
		return errors.New(usage)
	}

	if args[0] == "--help" || args[0] == "-h" {
		_, err := fmt.Fprintln(out, usage)

		return err
	}

	file, err := os.Open(args[0])
	if err != nil {
		return errors.New("archive: cannot open plugin file")
	}

	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, plugins.MaxPackageBytes+1))
	if err != nil {
		return errors.New("archive: cannot read plugin file")
	}

	if err := plugins.Check(ctx, data, pluginruntime.ValidateModule); err != nil {
		return err
	}

	_, err = fmt.Fprintln(out, "Valid plugin package")

	return err
}
