package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
)

const (
	maxManifest = 256 << 10
	maxTasks    = 48
	maxEdges    = 256
)

type Manifest struct {
	Tasks []Task `json:"tasks"`
}

type Task struct {
	ID     string   `json:"id"`
	Op     string   `json:"op"`
	Inputs []string `json:"inputs"`
	Needs  []string `json:"needs"`
}

var taskID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,31}$")

func readManifest(path string) (Manifest, error) {
	var manifest Manifest
	info, err := os.Stat(path)
	if err != nil {
		return manifest, err
	}
	if !info.Mode().IsRegular() {
		return manifest, fmt.Errorf("manifest must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return manifest, err
	}
	defer file.Close()
	data, err := readBounded(file, maxManifest)
	if err != nil {
		return manifest, err
	}
	if err := decodeStrict(data, &manifest); err != nil {
		return manifest, fmt.Errorf("invalid manifest: %w", err)
	}
	return manifest, nil
}

func readBounded(reader io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err == nil && len(data) > limit {
		return nil, fmt.Errorf("exceeds the %d-byte limit", limit)
	}
	return data, err
}

func decodeStrict(data []byte, result any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(result); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	return nil
}

func validatePath(name string) bool {
	return len(name) <= 240 && fs.ValidPath(name) && name != "." &&
		!strings.ContainsAny(name, "\\:\x00\r\n\t")
}

// order validates the entire graph before the build touches the cache.
func order(manifest Manifest) ([]Task, error) {
	if len(manifest.Tasks) == 0 || len(manifest.Tasks) > maxTasks {
		return nil, fmt.Errorf("declare between 1 and %d tasks", maxTasks)
	}
	tasks := make(map[string]Task, len(manifest.Tasks))
	ids := make([]string, 0, len(manifest.Tasks))
	edges := 0
	for _, task := range manifest.Tasks {
		if !taskID.MatchString(task.ID) {
			return nil, fmt.Errorf("invalid task ID %q", task.ID)
		}
		if _, exists := tasks[task.ID]; exists {
			return nil, fmt.Errorf("duplicate task %q", task.ID)
		}
		switch task.Op {
		case "concat", "upper", "lines":
		default:
			return nil, fmt.Errorf("task %q has unknown operation %q", task.ID, task.Op)
		}
		edges += len(task.Inputs) + len(task.Needs)
		if len(task.Inputs)+len(task.Needs) == 0 || edges > maxEdges {
			return nil, fmt.Errorf("task %q needs an input or dependency; the graph supports up to %d total references", task.ID, maxEdges)
		}
		inputs := make(map[string]bool)
		for _, name := range task.Inputs {
			if !validatePath(name) || inputs[name] {
				return nil, fmt.Errorf("task %q has an invalid or duplicate input %q", task.ID, name)
			}
			inputs[name] = true
		}
		tasks[task.ID] = task
		ids = append(ids, task.ID)
	}
	sort.Strings(ids)
	color := make(map[string]uint8)
	sorted := make([]Task, 0, len(tasks))
	var visit func(string) error
	visit = func(id string) error {
		switch color[id] {
		case 1:
			return fmt.Errorf("dependency cycle includes %q", id)
		case 2:
			return nil
		}
		task, exists := tasks[id]
		if !exists {
			return fmt.Errorf("unknown task dependency %q", id)
		}
		color[id] = 1
		deps := make(map[string]bool)
		for _, dep := range task.Needs {
			if deps[dep] {
				return fmt.Errorf("task %q repeats dependency %q", id, dep)
			}
			deps[dep] = true
			if err := visit(dep); err != nil {
				return err
			}
		}
		color[id] = 2
		sorted = append(sorted, task)
		return nil
	}
	for _, id := range ids {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return sorted, nil
}
