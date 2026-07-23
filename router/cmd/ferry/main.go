// Command ferry builds and validates route centroids and prints decision stats.
//
//	ferry build    [-config c] [-routes routes.yaml] [-out centroids.json]
//	ferry validate [-config c] [-routes routes.yaml]
//	ferry stats    [-config c] [-log decisions.jsonl]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/pat-nel87/ferry/router/internal/classify"
	"github.com/pat-nel87/ferry/router/internal/config"
	"github.com/pat-nel87/ferry/router/internal/embed"
	"github.com/pat-nel87/ferry/router/internal/telemetry"
)

// buildEmbedTimeout is generous: build and validate are offline batch jobs, not
// latency-critical like the request path.
const buildEmbedTimeout = 30 * time.Second

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "build":
		err = cmdBuild(os.Args[2:])
	case "validate":
		err = cmdValidate(os.Args[2:])
	case "stats":
		err = cmdStats(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `ferry - route centroid tooling

usage:
  ferry build    [-config c] [-routes routes.yaml] [-out centroids.json]
  ferry validate [-config c] [-routes routes.yaml]
  ferry stats    [-config c] [-log decisions.jsonl]

build and validate embed the routes.yaml examples via the configured embedding
backend. stats summarizes the decision log.
`)
}

// embedClientFor builds an embedding client from config, requiring an endpoint.
func embedClientFor(cfg config.Config) (*embed.Client, error) {
	c := embed.New(cfg.Embedding.Endpoint, cfg.Embedding.Model, buildEmbedTimeout)
	if !c.Configured() {
		return nil, fmt.Errorf("no embedding endpoint configured (set embedding.endpoint in the config)")
	}
	return c, nil
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	configPath := fs.String("config", "", "daemon config YAML (for embedding endpoint and model)")
	routesPath := fs.String("routes", "routes.yaml", "routes definition file")
	outPath := fs.String("out", "centroids.json", "output centroids file")
	fs.Parse(args)

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	client, err := embedClientFor(cfg)
	if err != nil {
		return err
	}
	rf, err := classify.LoadRoutesFile(*routesPath)
	if err != nil {
		return err
	}
	if rf.EmbeddingModel != "" && rf.EmbeddingModel != cfg.Embedding.Model {
		fmt.Fprintf(os.Stderr, "warning: routes.yaml embedding_model %q differs from config %q; using config model for centroids\n",
			rf.EmbeddingModel, cfg.Embedding.Model)
	}

	ctx := context.Background()
	fmt.Fprintf(os.Stderr, "embedding examples via %s ...\n", cfg.Embedding.Endpoint)
	vecs, err := classify.EmbedRoutes(ctx, rf, client.Embed)
	if err != nil {
		return err
	}
	cent, err := classify.BuildCentroids(vecs, cfg.Embedding.Model, telemetry.Now())
	if err != nil {
		return err
	}
	if err := cent.Save(*outPath); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d routes, dimension %d, model %s\n", *outPath, len(cent.Routes), cent.Dimension, cent.Model)
	for _, r := range rf.Routes {
		if rc, ok := cent.Routes[r.Name]; ok {
			fmt.Printf("  %-10s %d examples\n", r.Name, rc.ExampleCount)
		}
	}
	return nil
}

func cmdValidate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	configPath := fs.String("config", "", "daemon config YAML (for embedding endpoint and model)")
	routesPath := fs.String("routes", "routes.yaml", "routes definition file")
	fs.Parse(args)

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	client, err := embedClientFor(cfg)
	if err != nil {
		return err
	}
	rf, err := classify.LoadRoutesFile(*routesPath)
	if err != nil {
		return err
	}

	ctx := context.Background()
	fmt.Fprintf(os.Stderr, "embedding examples via %s ...\n", cfg.Embedding.Endpoint)
	vecs, err := classify.EmbedRoutes(ctx, rf, client.Embed)
	if err != nil {
		return err
	}
	m := classify.Validate(vecs, classify.ValidateConfig{})
	fmt.Print(classify.FormatConfusion(m))
	return nil
}

func cmdStats(args []string) error {
	fs := flag.NewFlagSet("stats", flag.ExitOnError)
	configPath := fs.String("config", "", "daemon config YAML (for log path)")
	logPath := fs.String("log", "", "decision log path (overrides config)")
	fs.Parse(args)

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	path := cfg.Telemetry.LogPath
	if *logPath != "" {
		path = *logPath
	}
	s, err := telemetry.ComputeStats(path)
	if err != nil {
		return err
	}
	fmt.Print(s.Format())
	return nil
}
