//go:build !production

package devspark

import (
	"context"

	"campfire/internal/shared/model"
)

// Console subscribes to console events for a server on the addressed Spark.
func (r *Runtime) Console(ctx context.Context, spark, server string, emit func(model.ConsoleEvent) error) error {
	n, ctx, done, err := r.connect(ctx, spark)
	if err != nil {
		return err
	}
	defer done()

	return n.session.Console(ctx, server, emit)
}

// SparkLogs subscribes to node diagnostics rather than a server console.
func (r *Runtime) SparkLogs(ctx context.Context, spark string, emit func(model.ConsoleEvent) error) error {
	n, ctx, done, err := r.connect(ctx, spark)
	if err != nil {
		return err
	}
	defer done()

	return n.session.SparkLogs(ctx, emit)
}
