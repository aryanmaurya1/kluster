package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/aryanmaurya1/kluster/internal/api"
	"github.com/aryanmaurya1/kluster/internal/config"
	"github.com/aryanmaurya1/kluster/internal/health"
	"github.com/aryanmaurya1/kluster/internal/k8s"
	"github.com/aryanmaurya1/kluster/internal/metrics"
	"github.com/aryanmaurya1/kluster/internal/sleep"
	"github.com/aryanmaurya1/kluster/internal/static"
	"github.com/aryanmaurya1/kluster/internal/store"
)

//go:embed web/dist
var webFS embed.FS

func main() {
	cfg := config.Load()
	st := store.New()
	st.SetClusterName(cfg.ClusterName)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup

	staticWatcher := static.NewWatcher(cfg.StaticConfigPath, st, 2*time.Second)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := staticWatcher.Run(ctx); err != nil {
			log.Printf("static watcher stopped: %v", err)
		}
	}()

	if cfg.HealthCheck.Enabled {
		healthChecker := health.NewChecker(st, cfg.HealthCheck)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := healthChecker.Run(ctx); err != nil {
				log.Printf("health checker stopped: %v", err)
			}
		}()
	}

	var readyFn api.ReadinessCheck
	var sleepCtrl *sleep.Controller
	var workloadOps *k8s.WorkloadOps
	if clients, err := k8s.NewClients(); err != nil {
		log.Printf("warning: kubernetes client unavailable (%v); running without cluster discovery", err)
	} else {
		k8sWatcher := k8s.NewWatcher(clients, cfg, st)
		readyFn = k8sWatcher.Ready
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := k8sWatcher.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("kubernetes watcher stopped: %v", err)
			}
		}()

		workloadOps = k8s.NewWorkloadOps(clients.Typed, st, cfg.Sleep.ProtectedNamespaces, cfg.Sleep.Enabled)

		if cfg.Metrics.Enabled {
			metricsCollector := metrics.NewCollector(clients.Typed, st, cfg.Metrics)
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := metricsCollector.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("metrics collector stopped: %v", err)
				}
			}()
		}

		if cfg.Sleep.Enabled {
			scaler := sleep.NewK8sScaler(clients.Typed)
			scraper := sleep.NewTraefikScraper(
				clients.Typed,
				cfg.Sleep.TraefikMetricsURLs,
				cfg.Sleep.TraefikNamespace,
				cfg.Sleep.TraefikPodSelector,
				cfg.Sleep.TraefikMetricsPort,
			)
			sleepCtrl = sleep.NewController(cfg.Sleep, st, scaler, scraper)
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := sleepCtrl.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("sleep controller stopped: %v", err)
				}
			}()
			log.Printf("wake-on-http & auto-sleep enabled (default idle: %s, poll: %s)", cfg.Sleep.DefaultIdle, cfg.Sleep.PollInterval)
		}
	}

	mux := http.NewServeMux()
	apiServer := api.NewServer(st, readyFn)
	if sleepCtrl != nil {
		apiServer.SetSleepController(sleepCtrl)
	}
	if workloadOps != nil {
		apiServer.SetWorkloadOps(workloadOps)
	}
	apiServer.RegisterRoutes(mux)

	staticSub, err := fs.Sub(webFS, "web/dist")
	if err != nil {
		log.Fatalf("failed to load embedded web assets: %v", err)
	}
	mux.Handle("/", api.SPAFileServer(staticSub))

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           api.SecurityHeaders(mux),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("kluster listening on %s", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down kluster")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
	wg.Wait()
}
