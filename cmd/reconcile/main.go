// Command reconcile is the daily gold-price reconciliation tool. It reads the
// headquarters benchmark gold price, per-store sales流水 and inventory台账,
// produces a difference report (dry-run) and, after confirmation, commits the
// result idempotently.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"goldrecon/internal/audit"
	"goldrecon/internal/config"
	"goldrecon/internal/reconcile"
	"goldrecon/internal/state"
)

func main() {
	configPath := flag.String("config", "config.json", "path to config JSON")
	modeFlag := flag.String("mode", "", "dry-run|commit; overrides config dry_run when set")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	mode := reconcile.ModeDryRun
	switch {
	case *modeFlag == "dry-run":
		mode = reconcile.ModeDryRun
	case *modeFlag == "commit":
		mode = reconcile.ModeCommit
	case *modeFlag == "":
		if !cfg.DryRun {
			mode = reconcile.ModeCommit
		}
	default:
		log.Fatalf("unknown mode %q (use dry-run|commit)", *modeFlag)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runID, err := reconcile.ComputeRunID(cfg)
	if err != nil {
		log.Fatalf("run id: %v", err)
	}
	lg, err := audit.New(cfg.AuditLog, runID)
	if err != nil {
		log.Fatalf("audit: %v", err)
	}
	defer lg.Close()

	mgr, err := state.New(cfg.StateDir)
	if err != nil {
		log.Fatalf("state: %v", err)
	}

	eng := reconcile.NewEngine(cfg, lg, mgr)
	report, err := eng.Run(ctx, mode)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			log.Printf("cancelled: %v", err)
			os.Exit(130)
		}
		log.Fatalf("run: %v", err)
	}

	summary, _ := json.MarshalIndent(report.Summary, "", "  ")
	fmt.Printf("reconciliation complete (mode=%s, run=%s)\n%s\n", mode, report.RunID, summary)
	if report.AlreadyCommitted {
		fmt.Println("note: run was already committed; no changes applied")
	}
	if report.Summary.CriticalAlerts > 0 {
		fmt.Printf("note: %d critical alert(s) raised; review report before commit\n", report.Summary.CriticalAlerts)
		os.Exit(1)
	}
}
