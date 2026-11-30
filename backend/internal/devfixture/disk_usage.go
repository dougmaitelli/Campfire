//go:build !production

package devfixture

import (
	"campfire/internal/shared/model"
	"campfire/internal/spark/runtime/fileops/diskusage"
	"context"
	"io"
	"path"
	"strings"
	"time"
)

type usageNode struct {
	entry    model.FileEntry
	children map[string]*usageNode
	names    []string
}

func (n *usageNode) Names(limit int) ([]string, error) {
	count := min(limit, len(n.names))
	batch := n.names[:count]

	n.names = n.names[count:]
	if len(n.names) == 0 {
		return batch, io.EOF
	}

	return batch, nil
}
func (n *usageNode) Inspect(name string) (model.FileEntry, diskusage.Directory, error) {
	child := n.children[name]
	if child.entry.Kind == model.FileKindDirectory {
		return child.entry, child, nil
	}

	return child.entry, nil, nil
}
func (n *usageNode) Close() error { return nil }

// DiskUsage exposes mock file metadata to the same bounded walker as Spark.
func DiskUsage(ctx context.Context, q model.FileRequest, files map[string]string, modes map[string]uint32, modified time.Time, size func(string) int64) (model.FileResult, error) {
	prefix := ""
	if q.Path != "." {
		prefix = q.Path + "/"
		if _, ok := files[prefix]; !ok {
			return model.FileResult{}, &model.FileError{Code: model.FileNotFound, Message: "Folder not found."}
		}
	}

	root := &usageNode{}

	for key, value := range files {
		rel, ok := strings.CutPrefix(key, prefix)
		if !ok || rel == "" {
			continue
		}

		parts := strings.Split(strings.TrimSuffix(rel, "/"), "/")
		node := root

		p := q.Path
		for i, part := range parts {
			p = path.Join(p, part)

			if node.children == nil {
				node.children = map[string]*usageNode{}
			}

			child := node.children[part]
			if child == nil {
				child = &usageNode{entry: model.FileEntry{Kind: model.FileKindDirectory, Mode: 0755, ModifiedAt: modified}}
				node.children[part] = child
				node.names = append(node.names, part)
			}

			if i == len(parts)-1 && !strings.HasSuffix(key, "/") {
				child.entry.Kind = model.FileKindFile
				child.entry.Mode = 0644
				child.entry.Size = size(value)
			}

			if mode, ok := modes[p]; ok {
				child.entry.Mode = mode
			}

			node = child
		}
	}

	return diskusage.Scan(ctx, q, root)
}
