package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func main() {
	if err := command(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "BuildGraph:", err)
		os.Exit(1)
	}
}

func command(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		args = []string{"demo"}
	}
	switch args[0] {
	case "demo":
		scenario := "cold"
		if len(args) == 2 {
			scenario = args[1]
		} else if len(args) > 2 {
			return fmt.Errorf("usage: buildgraph demo [cold|warm|edit|corrupt]")
		}
		report, err := demo(scenario)
		return printReport(stdout, report, err)
	case "build":
		flags := flag.NewFlagSet("build", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		path := flags.String("manifest", "pipeline.json", "manifest file")
		root := flags.String("root", ".", "directory containing inputs")
		cache := flags.String("cache", ".buildgraph-cache", "cache directory")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("usage: buildgraph build [-manifest FILE] [-root DIR] [-cache DIR]")
		}
		manifest, err := readManifest(*path)
		if err != nil {
			return err
		}
		report, err := runBuild(*root, *cache, manifest)
		return printReport(stdout, report, err)
	case "artifact":
		flags := flag.NewFlagSet("artifact", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		key := flags.String("key", "", "task cache key")
		cache := flags.String("cache", ".buildgraph-cache", "cache directory")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		_, err := hex.DecodeString(*key)
		if flags.NArg() != 0 || err != nil || len(*key) != 64 || *key != strings.ToLower(*key) {
			return fmt.Errorf("usage: buildgraph artifact -key SHA256 [-cache DIR]")
		}
		return writeArtifact(stdout, *cache, *key)
	case "serve":
		port := 8201
		if len(args) == 2 {
			value, err := strconv.Atoi(args[1])
			if err != nil || value < 1 || value > 65535 {
				return fmt.Errorf("port must be between 1 and 65535")
			}
			port = value
		} else if len(args) > 2 {
			return fmt.Errorf("usage: buildgraph serve [PORT]")
		}
		return serve(port)
	default:
		return fmt.Errorf("usage: buildgraph [demo|build|artifact|serve]")
	}
}

func printReport(stdout io.Writer, report Report, err error) error {
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

func writeArtifact(stdout io.Writer, directory, key string) error {
	cache, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer cache.Close()
	result, status, err := cached(cache, key)
	if err != nil {
		return err
	}
	if status != "reused" {
		return fmt.Errorf("artifact is missing or corrupt; rerun the build")
	}
	_, err = stdout.Write(result.Data)
	return err
}

func serve(port int) error {
	address := fmt.Sprintf("127.0.0.1:%d", port)
	server := http.Server{
		Addr: address, Handler: handler(), ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 6 * time.Second, WriteTimeout: 15 * time.Second,
		IdleTimeout: 20 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	fmt.Fprintln(os.Stderr, "BuildGraph: http://"+address)
	return server.ListenAndServe()
}

func handler() http.Handler {
	slots := make(chan struct{}, 4)
	static := map[string]string{
		"/": "index.html", "/index.html": "index.html",
		"/app.js": "app.js", "/style.css": "style.css",
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use GET"})
			return
		}
		if name, ok := static[r.URL.Path]; ok {
			http.ServeFile(w, r, "web/"+name)
			return
		}
		if r.URL.Path != "/api/demo" {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "route not found"})
			return
		}
		scenario := r.URL.Query().Get("scenario")
		if scenario == "" {
			scenario = "cold"
		}
		if scenario != "cold" && scenario != "warm" && scenario != "edit" && scenario != "corrupt" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "choose cold, warm, edit, or corrupt"})
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "demo runner is busy"})
			return
		}
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			return
		}
		report, err := demo(scenario)
		if err != nil {
			fmt.Fprintln(os.Stderr, "BuildGraph demo:", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "demo work area unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, report)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
