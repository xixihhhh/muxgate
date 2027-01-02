package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/mcp"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/server"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/vault"
	"github.com/xixihhhh/muxgate/internal/vcr"
	"github.com/xixihhhh/muxgate/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}
	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "serve":
		err = cmdServe(args)
	case "mcp":
		err = cmdMCP(args)
	case "catalog":
		err = cmdCatalog(args)
	case "estimate":
		err = cmdEstimate(args)
	case "submit":
		err = cmdSubmit(args)
	case "budget":
		err = cmdBudget(args)
	case "doctor":
		err = cmdDoctor(args)
	case "version", "-v", "--version":
		fmt.Println(version.Full())
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", sub)
		printUsage()
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`MuxGate — Open-Source Async Multimodal Media Gateway (%s)

Usage:
  muxgate <command> [flags]

Commands:
  serve       Start HTTP gateway API + embedded 4-Tab Web Dashboard + SSE
  mcp         Start native JSON-RPC 2.0 stdio MCP server (10 guarded tools)
  catalog     List built-in multimodal models, upstream IDs, pricing & lifecycle status
  estimate    Pre-flight USD cost estimation & cross-provider comparison
  submit      Submit a media job, wait for completion, and optionally save asset
  budget      Inspect daily/monthly spend, remaining caps, and cache savings
  doctor      Verify config, data directory, provider keys, and local endpoints
  version     Print version information

Run "muxgate <command> -h" for command flags.
`, version.Version)
}

func buildEngine(cfgPath, dataDir, mode, addr string) (*engine.Engine, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	if dataDir != "" {
		cfg.DataDir = dataDir
		cfg.Storage.AssetsDir = filepath.Join(dataDir, "assets")
		cfg.VCR.Dir = filepath.Join(dataDir, "cassettes")
	}
	if mode != "" {
		cfg.Mode = media.Mode(strings.ToLower(mode))
	}
	if addr != "" {
		cfg.Server.Addr = addr
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	cat, err := catalog.LoadWithOverride(cfg.Pricing.File)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	v, err := vault.New(cfg.Storage.AssetsDir, cfg.Server.PublicURL, cfg.Storage.S3)
	if err != nil {
		st.Close()
		return nil, err
	}
	rec, err := vcr.NewRecorder(cfg.VCR.Dir, cfg.VCR.Record)
	if err != nil {
		st.Close()
		return nil, err
	}
	reg := provider.NewRegistry(cfg, nil)
	return engine.New(cfg, cat, st, v, rec, reg), nil
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to muxgate.yaml config file")
	addr := fs.String("addr", "", "HTTP listen address (default 127.0.0.1:8787)")
	mode := fs.String("mode", "", "Gateway mode: live | vcr | dry-run")
	dataDir := fs.String("data-dir", "", "Persistent data directory (WAL + assets + cassettes)")
	_ = fs.Parse(args)

	eng, err := buildEngine(*cfgPath, *dataDir, *mode, *addr)
	if err != nil {
		return err
	}
	defer eng.Store().Close()
	srv := server.New(eng)
	httpSrv := &http.Server{
		Addr:              eng.Config().Server.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shCtx)
	}()

	slog.Info("muxgate listening",
		"addr", eng.Config().Server.Addr,
		"mode", eng.Config().Mode,
		"data_dir", eng.Config().DataDir,
		"dashboard", "http://"+eng.Config().Server.Addr+"/",
	)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to muxgate.yaml config file")
	mode := fs.String("mode", "", "Gateway mode: live | vcr | dry-run")
	dataDir := fs.String("data-dir", "", "Persistent data directory")
	_ = fs.Parse(args)

	// Log strictly to stderr so stdio JSON-RPC stream remains uncorrupted.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	eng, err := buildEngine(*cfgPath, *dataDir, *mode, "")
	if err != nil {
		return err
	}
	defer eng.Store().Close()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return mcp.NewServer(eng).ServeStdio(ctx, os.Stdin, os.Stdout)
}

func cmdCatalog(args []string) error {
	fs := flag.NewFlagSet("catalog", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to muxgate.yaml")
	modality := fs.String("modality", "", "Optional modality filter: video | image | audio")
	status := fs.String("status", "", "Optional lifecycle filter: active | legacy | deprecated")
	licenseTier := fs.String("license-tier", "", "Optional license tier filter: commercial-api | open-weights-apache2 | open-weights-community | local-demo")
	asJSON := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	cat, err := catalog.LoadWithOverride(cfg.Pricing.File)
	if err != nil {
		return err
	}
	specs := cat.List(media.Modality(strings.ToLower(strings.TrimSpace(*modality))))
	stFilter := strings.ToLower(strings.TrimSpace(*status))
	ltFilter := strings.ToLower(strings.TrimSpace(*licenseTier))
	filtered := make([]catalog.ModelSpec, 0, len(specs))
	for _, sp := range specs {
		if stFilter != "" && strings.ToLower(sp.Status) != stFilter {
			continue
		}
		if ltFilter != "" && strings.ToLower(sp.LicenseTier) != ltFilter {
			continue
		}
		filtered = append(filtered, sp)
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{
			"version":  cat.Version,
			"currency": cat.Currency,
			"note":     cat.Note,
			"total":    len(filtered),
			"models":   filtered,
		})
	}
	fmt.Printf("MuxGate Catalog %s (%d models, %s)\n", cat.Version, len(filtered), cat.Currency)
	fmt.Printf("%-20s %-10s %-34s %-7s %-14s %-11s %-23s %s\n", "MODEL", "PROVIDER", "UPSTREAM_MODEL", "TYPE", "REF_PRICE", "STATUS", "LICENSE_TIER", "REPLACEMENT")
	for _, sp := range filtered {
		price := fmt.Sprintf("$%.4f/%s", sp.UnitPriceUSD, sp.Unit)
		if sp.Local && sp.UnitPriceUSD == 0 {
			price = "$0.00 (local)"
		}
		lt := sp.LicenseTier
		if lt == "" {
			lt = "-"
		}
		repl := sp.Replacement
		if repl == "" {
			repl = "-"
		}
		fmt.Printf("%-20s %-10s %-34s %-7s %-14s %-11s %-23s %s\n",
			sp.ID, sp.Provider, sp.UpstreamModel, sp.Modality, price, sp.Status, lt, repl)
	}
	return nil
}

func cmdEstimate(args []string) error {
	fs := flag.NewFlagSet("estimate", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to muxgate.yaml")
	model := fs.String("model", "seedance-2.6", "Model ID or alias")
	duration := fs.Float64("duration", 5, "Duration in seconds (video)")
	resolution := fs.String("resolution", "1080p", "Target resolution (e.g. 720p, 1080p, 4k, 1024x1024)")
	audio := fs.Bool("audio", false, "Include synchronized audio multiplier")
	prompt := fs.String("prompt", "", "Prompt text (used for audio/TTS character pricing)")
	count := fs.Int("count", 1, "Number of outputs")
	compare := fs.Bool("compare", true, "Compare across providers in the same modality")
	asJSON := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(args)

	eng, err := buildEngine(*cfgPath, "", "", "")
	if err != nil {
		return err
	}
	defer eng.Store().Close()
	resp, err := eng.Estimate(media.EstimateRequest{
		Model:       *model,
		Prompt:      *prompt,
		DurationSec: *duration,
		Resolution:  *resolution,
		Audio:       *audio,
		Count:       *count,
		Compare:     *compare,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(resp)
	}
	p := resp.Primary
	fmt.Printf("Model:      %s (%s)\n", p.Model, p.DisplayName)
	fmt.Printf("Provider:   %s\n", p.Provider)
	fmt.Printf("Status:     %s\n", p.Status)
	if p.LicenseTier != "" {
		fmt.Printf("License:    %s\n", p.LicenseTier)
	}
	if resp.Replacement != "" {
		fmt.Printf("Replace:    %s\n", resp.Replacement)
	}
	if resp.Warning != "" {
		fmt.Printf("Warning:    %s\n", resp.Warning)
	}
	fmt.Printf("Estimate:   $%.4f USD  (%s)\n", p.EstimatedUSD, p.Breakdown)
	if len(resp.Comparisons) > 0 {
		fmt.Println("\nCross-provider comparison:")
		for _, c := range resp.Comparisons {
			tags := make([]string, 0, 3)
			if c.LicenseTier != "" {
				tags = append(tags, c.LicenseTier)
			}
			if c.Local {
				tags = append(tags, "local")
			}
			if c.Status == catalog.StatusLegacy || c.Status == catalog.StatusDeprecated {
				tags = append(tags, c.Status)
			}
			tag := ""
			if len(tags) > 0 {
				tag = " [" + strings.Join(tags, ", ") + "]"
			}
			fmt.Printf("  %-20s %-10s $%.4f  (%s)%s\n", c.Model, c.Provider, c.EstimatedUSD, c.Breakdown, tag)
		}
	}
	return nil
}

func cmdSubmit(args []string) error {
	fs := flag.NewFlagSet("submit", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to muxgate.yaml")
	serverURL := fs.String("server", "", "Remote/local running MuxGate URL (e.g. http://127.0.0.1:8787)")
	mode := fs.String("mode", "", "Mode when running embedded (live|vcr|dry-run)")
	dataDir := fs.String("data-dir", "", "Data directory when running embedded")
	model := fs.String("model", "seedance-2.5", "Model ID")
	prompt := fs.String("prompt", "", "Generation prompt")
	duration := fs.Float64("duration", 5, "Duration in seconds")
	resolution := fs.String("resolution", "1080p", "Resolution")
	aspect := fs.String("aspect", "16:9", "Aspect ratio")
	audio := fs.Bool("audio", false, "Enable audio")
	maxCost := fs.Float64("max-cost", 5.0, "Hard USD cap for this job")
	cachePolicy := fs.String("cache", "default", "Cache policy: default|bypass|refresh|only")
	outPath := fs.String("out", "", "Optional output file path to copy/download the resulting asset")
	_ = fs.Parse(args)

	if strings.TrimSpace(*prompt) == "" {
		return fmt.Errorf("--prompt is required")
	}
	mc := *maxCost
	req := media.JobRequest{
		Model:       *model,
		Prompt:      *prompt,
		DurationSec: *duration,
		Resolution:  *resolution,
		AspectRatio: *aspect,
		Audio:       *audio,
		Cache:       media.CachePolicy(*cachePolicy),
		MaxCostUSD:  &mc,
		Wait:        true,
	}

	var job *media.Job
	if *serverURL != "" {
		b, _ := json.Marshal(req)
		resp, err := http.Post(strings.TrimRight(*serverURL, "/")+"/v1/media/jobs", "application/json", bytes.NewReader(b))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			return fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		var j media.Job
		if err := json.Unmarshal(raw, &j); err != nil {
			return err
		}
		job = &j
	} else {
		eng, err := buildEngine(*cfgPath, *dataDir, *mode, "")
		if err != nil {
			return err
		}
		defer eng.Store().Close()
		j, err := eng.Submit(context.Background(), req)
		if err != nil {
			return err
		}
		job = j
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(job)

	if *outPath != "" && len(job.Assets) > 0 {
		asset := job.Assets[0]
		if *serverURL != "" {
			u := strings.TrimRight(*serverURL, "/") + asset.URL
			resp, err := http.Get(u)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil {
				return err
			}
			if err := os.WriteFile(*outPath, data, 0o644); err != nil {
				return err
			}
		} else if asset.LocalPath != "" {
			data, err := os.ReadFile(asset.LocalPath)
			if err != nil {
				return err
			}
			if err := os.WriteFile(*outPath, data, 0o644); err != nil {
				return err
			}
		}
		fmt.Fprintf(os.Stderr, "Saved asset to %s\n", *outPath)
	}
	return nil
}

func cmdBudget(args []string) error {
	fs := flag.NewFlagSet("budget", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to muxgate.yaml")
	dataDir := fs.String("data-dir", "", "Data directory")
	serverURL := fs.String("server", "", "Query running MuxGate server URL")
	asJSON := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(args)

	var st media.BudgetStatus
	if *serverURL != "" {
		resp, err := http.Get(strings.TrimRight(*serverURL, "/") + "/v1/budget")
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			return err
		}
	} else {
		eng, err := buildEngine(*cfgPath, *dataDir, "", "")
		if err != nil {
			return err
		}
		defer eng.Store().Close()
		st = eng.Budget().Status()
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	fmt.Printf("Daily Spend:     $%.4f / $%.2f  (remaining $%.4f)\n", st.DailySpentUSD, st.DailyLimitUSD, st.DailyRemainingUSD)
	fmt.Printf("Monthly Spend:   $%.4f / $%.2f  (remaining $%.4f)\n", st.MonthlySpentUSD, st.MonthlyLimitUSD, st.MonthlyRemainingUSD)
	fmt.Printf("Per-Job Cap:     $%.2f\n", st.PerJobLimitUSD)
	fmt.Printf("Saved by Cache:  $%.4f  (%d hits / %d misses, %.1f%% hit rate)\n", st.SavedUSD, st.CacheHits, st.CacheMisses, st.CacheHitRate*100)
	fmt.Printf("Total Jobs:      %d  (dry-run: %d, vcr-replays: %d, fallbacks: %d, budget-blocks: %d)\n",
		st.TotalJobs, st.DryRunJobs, st.VCRReplays, st.FallbackRecoveries, st.BudgetRejections)
	return nil
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to muxgate.yaml")
	dataDir := fs.String("data-dir", "", "Data directory")
	_ = fs.Parse(args)

	eng, err := buildEngine(*cfgPath, *dataDir, "", "")
	if err != nil {
		return err
	}
	defer eng.Store().Close()
	cfg := eng.Config()
	fmt.Printf("MuxGate Doctor (%s)\n", version.Full())
	fmt.Printf("Mode:       %s\n", cfg.Mode)
	fmt.Printf("Listen:     %s\n", cfg.Server.Addr)
	fmt.Printf("Data Dir:   %s\n", cfg.DataDir)
	fmt.Printf("Assets Dir: %s\n", cfg.Storage.AssetsDir)
	fmt.Printf("VCR Dir:    %s (%d cassettes)\n", cfg.VCR.Dir, eng.VCR().Count())
	fmt.Printf("Catalog:    %d models loaded (version %s)\n", len(eng.Catalog().List("")), eng.Catalog().Version)
	fmt.Printf("Budget:     daily=$%.2f monthly=$%.2f per_job=$%.2f\n\n", cfg.Budget.DailyUSD, cfg.Budget.MonthlyUSD, cfg.Budget.PerJobUSD)

	fmt.Println("Providers:")
	for _, h := range eng.Registry().HealthList() {
		mark := "○"
		state := "not configured"
		if h.Configured {
			mark = "✓"
			state = "ready"
		}
		fmt.Printf("  %s %-10s %-15s %-38s (%s)\n", mark, h.Name, state, h.BaseURL, h.AuthMode)
	}
	return nil
}
