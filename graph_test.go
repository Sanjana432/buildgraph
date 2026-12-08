package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T) (string, string, Manifest) {
	t.Helper()
	root, cache := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(root, "title.txt"), "Build graph\n")
	writeTestFile(t, filepath.Join(root, "meta.txt"), "release=v1\n")
	return root, cache, Manifest{Tasks: []Task{
		{ID: "lines", Op: "lines", Needs: []string{"bundle"}},
		{ID: "bundle", Op: "concat", Needs: []string{"normalize", "metadata"}},
		{ID: "metadata", Op: "concat", Inputs: []string{"meta.txt"}},
		{ID: "normalize", Op: "upper", Inputs: []string{"title.txt"}},
	}}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func buildFixture(t *testing.T, root, cache string, manifest Manifest) Report {
	t.Helper()
	report, err := runBuild(root, cache, manifest)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func expectCounts(t *testing.T, report Report, built, reused, repaired int) {
	t.Helper()
	if report.Built != built || report.Reused != reused || report.Repaired != repaired {
		t.Fatalf("got built=%d reused=%d repaired=%d; want %d/%d/%d",
			report.Built, report.Reused, report.Repaired, built, reused, repaired)
	}
}

func byTask(t *testing.T, report Report) map[string]Step {
	t.Helper()
	steps := make(map[string]Step, len(report.Steps))
	for _, step := range report.Steps {
		if _, exists := steps[step.ID]; exists {
			t.Fatalf("task %q appears twice", step.ID)
		}
		steps[step.ID] = step
	}
	return steps
}

func TestColdAndWarmBuild(t *testing.T) {
	root, cache, manifest := fixture(t)
	cold := buildFixture(t, root, cache, manifest)
	expectCounts(t, cold, 4, 0, 0)
	warm := buildFixture(t, root, cache, manifest)
	expectCounts(t, warm, 0, 4, 0)

	seen := make(map[string]bool)
	coldSteps := byTask(t, cold)
	expectOutput(t, coldSteps["bundle"], "BUILD GRAPH\nrelease=v1\n")
	expectOutput(t, coldSteps["lines"], "2\n")
	for _, step := range warm.Steps {
		for _, dep := range step.Needs {
			if !seen[dep] {
				t.Fatalf("%q ran before its dependency %q", step.ID, dep)
			}
		}
		seen[step.ID] = true
		first := coldSteps[step.ID]
		if step.Status != "reused" || step.Key == "" || step.Digest == "" ||
			step.Key != first.Key || step.Digest != first.Digest || step.Preview != first.Preview {
			t.Fatalf("warm result differs from cold output: first=%+v warm=%+v", first, step)
		}
	}
}

func expectOutput(t *testing.T, step Step, want string) {
	t.Helper()
	digest := sha256.Sum256([]byte(want))
	if step.Digest != hex.EncodeToString(digest[:]) || step.OutputBytes != len(want) {
		t.Fatalf("incorrect %q artifact for %q: %+v", step.ID, want, step)
	}
}

func TestEditInvalidatesOnlyDependentTasks(t *testing.T) {
	root, cache, manifest := fixture(t)
	before := byTask(t, buildFixture(t, root, cache, manifest))
	writeTestFile(t, filepath.Join(root, "title.txt"), "Changed title\n")
	edited := buildFixture(t, root, cache, manifest)
	expectCounts(t, edited, 3, 1, 0)
	after := byTask(t, edited)
	for _, id := range []string{"normalize", "bundle", "lines"} {
		if after[id].Status != "built" || after[id].Key == before[id].Key {
			t.Fatalf("%q did not rebuild with a new fingerprint: before=%+v after=%+v", id, before[id], after[id])
		}
	}
	if after["metadata"].Status != "reused" || after["metadata"].Key != before["metadata"].Key {
		t.Fatal("editing the title invalidated unrelated metadata")
	}
}

func TestCorruptArtifactIsRepairedWithoutRebuildingDependents(t *testing.T) {
	root, cache, manifest := fixture(t)
	original := byTask(t, buildFixture(t, root, cache, manifest))
	brokenKey := original["bundle"].Key
	record := cacheRecord{Key: brokenKey, Artifact: artifact{
		Data: []byte("changed bytes with the original checksum"), Digest: original["bundle"].Digest,
	}}
	corrupt, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(cache, brokenKey+".json"), string(corrupt))

	repaired := buildFixture(t, root, cache, manifest)
	expectCounts(t, repaired, 0, 3, 1)
	steps := byTask(t, repaired)
	bundle := steps["bundle"]
	if bundle.Status != "repaired" || bundle.Key != brokenKey || bundle.Digest != original["bundle"].Digest {
		t.Fatalf("repaired entry changed its key or expected output: %+v", bundle)
	}
	if steps["lines"].Status != "reused" {
		t.Fatal("a repaired output with the same digest should preserve downstream reuse")
	}
	expectCounts(t, buildFixture(t, root, cache, manifest), 0, 4, 0)
}

func TestRejectsInvalidGraph(t *testing.T) {
	for name, tasks := range map[string][]Task{
		"cycle": {
			{ID: "first", Op: "concat", Needs: []string{"second"}},
			{ID: "second", Op: "concat", Needs: []string{"first"}},
		},
		"unknown dependency": {{ID: "first", Op: "concat", Needs: []string{"missing"}}},
		"unknown operation":  {{ID: "first", Op: "missing", Inputs: []string{"title.txt"}}},
		"missing input":      {{ID: "first", Op: "concat", Inputs: []string{"missing.txt"}}},
		"duplicate IDs": {
			{ID: "first", Op: "concat", Inputs: []string{"title.txt"}},
			{ID: "first", Op: "concat", Inputs: []string{"meta.txt"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, cache, _ := fixture(t)
			if _, err := runBuild(root, cache, Manifest{Tasks: tasks}); err == nil {
				t.Fatal("invalid graph was accepted")
			}
		})
	}
}
