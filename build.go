package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	cacheVersion = 1
	maxArtifact  = 1 << 20
	maxSource    = 8 << 20
	maxRecord    = 2 << 20
)

type Report struct {
	Scenario string `json:"scenario,omitempty"`
	Built    int    `json:"built"`
	Reused   int    `json:"reused"`
	Repaired int    `json:"repaired"`
	Steps    []Step `json:"steps"`
	Demo     bool   `json:"demo"`
}

type Step struct {
	ID          string   `json:"id"`
	Op          string   `json:"op"`
	Needs       []string `json:"needs"`
	Status      string   `json:"status"`
	Key         string   `json:"key"`
	Digest      string   `json:"digest"`
	OutputBytes int      `json:"outputBytes"`
	Preview     string   `json:"preview"`
}

type artifact struct {
	Data   []byte
	Digest string
}

type namedDigest struct {
	Name   string
	Digest string
}

type taskIdentity struct {
	Version      int
	ID           string
	Operation    string
	Inputs       []namedDigest
	Dependencies []namedDigest
}

type cacheRecord struct {
	Key      string   `json:"key"`
	Artifact artifact `json:"artifact"`
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func artifactOf(data []byte) artifact {
	return artifact{Data: data, Digest: digest(data)}
}

func readSource(root *os.Root, name string) (artifact, error) {
	info, err := root.Stat(name)
	if err != nil {
		return artifact{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxArtifact {
		return artifact{}, fmt.Errorf("%q must be a regular file of at most 1 MiB", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return artifact{}, err
	}
	defer file.Close()
	data, err := readBounded(file, maxArtifact)
	if err != nil {
		return artifact{}, err
	}
	return artifactOf(data), nil
}

func runBuild(rootPath, cachePath string, manifest Manifest) (Report, error) {
	tasks, err := order(manifest)
	if err != nil {
		return Report{}, err
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return Report{}, err
	}
	defer root.Close()
	if err := os.MkdirAll(cachePath, 0700); err != nil {
		return Report{}, err
	}
	cache, err := os.OpenRoot(cachePath)
	if err != nil {
		return Report{}, err
	}
	defer cache.Close()

	sources := make(map[string]artifact)
	outputs := make(map[string]artifact)
	sourceBytes := 0
	report := Report{Steps: make([]Step, 0, len(tasks))}
	for _, task := range tasks {
		identity := taskIdentity{Version: cacheVersion, ID: task.ID, Operation: task.Op}
		parts := make([][]byte, 0, len(task.Inputs)+len(task.Needs))
		var partBytes int
		for _, name := range task.Inputs {
			part, exists := sources[name]
			if !exists {
				part, err = readSource(root, name)
				if err != nil {
					return Report{}, fmt.Errorf("task %q input %q: %w", task.ID, name, err)
				}
				sourceBytes += len(part.Data)
				if sourceBytes > maxSource {
					return Report{}, fmt.Errorf("aggregate source data exceeds 8 MiB")
				}
				sources[name] = part
			}
			identity.Inputs = append(identity.Inputs, namedDigest{Name: name, Digest: part.Digest})
			parts = append(parts, part.Data)
			partBytes += len(part.Data)
		}
		for _, dep := range task.Needs {
			part := outputs[dep]
			identity.Dependencies = append(identity.Dependencies, namedDigest{Name: dep, Digest: part.Digest})
			parts = append(parts, part.Data)
			partBytes += len(part.Data)
		}
		if partBytes > maxArtifact {
			return Report{}, fmt.Errorf("task %q combined data exceeds 1 MiB", task.ID)
		}
		encoded, err := json.Marshal(identity)
		if err != nil {
			return Report{}, err
		}
		key := digest(encoded)
		result, status, err := cached(cache, key)
		if err != nil {
			return Report{}, fmt.Errorf("task %q cache: %w", task.ID, err)
		}
		if status != "reused" {
			result = artifactOf(runOperation(task.Op, parts, partBytes))
			if err := writeCache(cache, key, result); err != nil {
				return Report{}, fmt.Errorf("task %q cache: %w", task.ID, err)
			}
		}
		outputs[task.ID] = result
		switch status {
		case "built":
			report.Built++
		case "reused":
			report.Reused++
		case "repaired":
			report.Repaired++
		}
		preview := strings.ToValidUTF8(string(result.Data[:min(len(result.Data), 180)]), "\uFFFD")
		report.Steps = append(report.Steps, Step{
			ID: task.ID, Op: task.Op, Needs: append([]string{}, task.Needs...),
			Status: status, Key: key, Digest: result.Digest, OutputBytes: len(result.Data), Preview: preview,
		})
	}
	return report, nil
}

func runOperation(op string, parts [][]byte, size int) []byte {
	output := make([]byte, 0, size)
	for _, part := range parts {
		output = append(output, part...)
	}
	switch op {
	case "upper":
		for index, code := range output {
			if code >= 'a' && code <= 'z' {
				output[index] = code - ('a' - 'A')
			}
		}
	case "lines":
		lineCount := bytes.Count(output, []byte{'\n'})
		if len(output) > 0 && output[len(output)-1] != '\n' {
			lineCount++
		}
		return []byte(strconv.Itoa(lineCount) + "\n")
	}
	return output
}

func cached(store *os.Root, key string) (artifact, string, error) {
	var record cacheRecord
	name := key + ".json"
	info, err := store.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return artifact{}, "built", nil
	}
	if err != nil {
		return artifact{}, "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxRecord {
		return artifact{}, "repaired", nil
	}
	file, err := store.Open(name)
	if err != nil {
		return artifact{}, "", err
	}
	defer file.Close()
	data, err := readBounded(file, maxRecord)
	if err != nil || decodeStrict(data, &record) != nil || record.Key != key ||
		len(record.Artifact.Data) > maxArtifact || record.Artifact.Digest != digest(record.Artifact.Data) {
		return artifact{}, "repaired", nil
	}
	return record.Artifact, "reused", nil
}

func writeCache(store *os.Root, key string, result artifact) error {
	data, err := json.Marshal(cacheRecord{Key: key, Artifact: result})
	if err != nil {
		return err
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	temporary := ".entry-" + hex.EncodeToString(random[:])
	file, err := store.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer store.Remove(temporary)
	_, writeErr := file.Write(data)
	var syncErr error
	if writeErr == nil {
		syncErr = file.Sync()
	}
	if err := errors.Join(writeErr, syncErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(filepath.Join(store.Name(), temporary), filepath.Join(store.Name(), key+".json"))
}
