package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func demo(scenario string) (Report, error) {
	switch scenario {
	case "cold", "warm", "edit", "corrupt":
	default:
		return Report{}, fmt.Errorf("choose cold, warm, edit, or corrupt")
	}

	directory, err := os.MkdirTemp("", "buildgraph-demo-")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(directory)
	root := filepath.Join(directory, "inputs")
	cache := filepath.Join(directory, "cache")
	if err := os.Mkdir(root, 0700); err != nil {
		return Report{}, err
	}
	for name, data := range map[string]string{
		"notes.txt":   "release candidate\ncheck documentation\n",
		"version.txt": "version=1.4.0\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			return Report{}, err
		}
	}
	manifest := Manifest{Tasks: []Task{
		{ID: "normalize", Op: "upper", Inputs: []string{"notes.txt"}},
		{ID: "metadata", Op: "concat", Inputs: []string{"version.txt"}},
		{ID: "bundle", Op: "concat", Needs: []string{"normalize", "metadata"}},
		{ID: "lines", Op: "lines", Needs: []string{"bundle"}},
	}}
	report, err := runBuild(root, cache, manifest)
	if err != nil {
		return Report{}, err
	}
	if scenario == "edit" {
		if err := os.WriteFile(filepath.Join(root, "notes.txt"),
			[]byte("release candidate\ncheck documentation\nverify packaging\n"), 0600); err != nil {
			return Report{}, err
		}
	}
	if scenario == "corrupt" {
		for _, step := range report.Steps {
			if step.ID == "bundle" {
				entry := filepath.Join(cache, step.Key+".json")
				altered, err := json.Marshal(cacheRecord{Key: step.Key, Artifact: artifact{
					Data: []byte("damaged artifact\n"), Digest: step.Digest,
				}})
				if err != nil {
					return Report{}, err
				}
				if err := os.WriteFile(entry, altered, 0600); err != nil {
					return Report{}, err
				}
			}
		}
	}
	if scenario != "cold" {
		report, err = runBuild(root, cache, manifest)
		if err != nil {
			return Report{}, err
		}
	}
	report.Scenario = scenario
	report.Demo = true
	return report, nil
}
