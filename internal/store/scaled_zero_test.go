package store

import (
	"testing"

	"github.com/aryanmaurya1/kluster/internal/model"
)

func TestScaledToZeroDetection(t *testing.T) {
	st := New()

	// 1. User manually scaled Deployment to 0 (no sleep enabled) -> ScaledToZero = true.
	st.UpsertK8sApp(model.App{
		ID:         "ingress/arr/arr/bazarr-lab-local",
		Name:       "Bazarr",
		URL:        "http://bazarr.lab.local",
		Namespace:  "arr",
		ServiceKey: "arr/bazarr",
		Source:     model.SourceIngress,
	})
	st.SetServiceSelector("arr/bazarr", map[string]string{"app": "bazarr"})
	st.SetWorkloadState("deployment/arr/bazarr", "arr", "bazarr", 0, map[string]string{"app": "bazarr"})

	// 2. Sleep-managed app scaled to 0 by kluster -> ScaledToZero = false.
	st.UpsertK8sApp(model.App{
		ID:         "ingress/ctnr/ctnr/brave-lab-local",
		Name:       "Brave",
		URL:        "http://brave.lab.local",
		Namespace:  "ctnr",
		ServiceKey: "ctnr/brave",
		Source:     model.SourceIngress,
	})
	st.SetServiceAnnotations("ctnr/brave", map[string]string{"kluster.io/sleep": "true"})
	st.SetServiceSelector("ctnr/brave", map[string]string{"app": "brave"})
	st.SetWorkloadState("deployment/ctnr/brave", "ctnr", "brave", 0, map[string]string{"app": "brave"})
	st.UpdateAppSleep("ingress/ctnr/ctnr/brave-lab-local", &model.SleepInfo{Enabled: true}, model.StatusSleeping)

	// 3. Running Deployment (replicas=1) that is crashing/down -> ScaledToZero = false.
	st.UpsertK8sApp(model.App{
		ID:         "ingress/arr/arr/radarr-lab-local",
		Name:       "Radarr",
		URL:        "http://radarr.lab.local",
		Namespace:  "arr",
		ServiceKey: "arr/radarr",
		Source:     model.SourceIngress,
	})
	st.SetServiceSelector("arr/radarr", map[string]string{"app": "radarr"})
	st.SetWorkloadState("deployment/arr/radarr", "arr", "radarr", 1, map[string]string{"app": "radarr"})
	st.UpdateAppStatus("ingress/arr/arr/radarr-lab-local", model.StatusDown)

	// 4. Static LAN app that is down -> ScaledToZero = false.
	st.SetStaticConfig([]model.App{
		{ID: "static/pihole", Name: "Pi-hole", URL: "http://dns.lab.local", Source: model.SourceStatic},
	}, nil)
	st.UpdateAppStatus("static/pihole", model.StatusDown)

	gotBazarr, ok := st.GetApp("ingress/arr/arr/bazarr-lab-local")
	if !ok || !gotBazarr.ScaledToZero {
		t.Fatalf("expected bazarr ScaledToZero=true, got ok=%v app=%+v", ok, gotBazarr)
	}

	gotBrave, ok := st.GetApp("ingress/ctnr/ctnr/brave-lab-local")
	if !ok || gotBrave.ScaledToZero {
		t.Fatalf("expected sleep-managed brave ScaledToZero=false, got ok=%v app=%+v", ok, gotBrave)
	}

	gotRadarr, ok := st.GetApp("ingress/arr/arr/radarr-lab-local")
	if !ok || gotRadarr.ScaledToZero {
		t.Fatalf("expected down replicas=1 radarr ScaledToZero=false, got ok=%v app=%+v", ok, gotRadarr)
	}

	gotStatic, ok := st.GetApp("static/pihole")
	if !ok || gotStatic.ScaledToZero {
		t.Fatalf("expected static app ScaledToZero=false, got ok=%v app=%+v", ok, gotStatic)
	}

	// Scaling bazarr back up to 1 clears ScaledToZero immediately.
	st.SetWorkloadState("deployment/arr/bazarr", "arr", "bazarr", 1, map[string]string{"app": "bazarr"})
	gotBazarr, _ = st.GetApp("ingress/arr/arr/bazarr-lab-local")
	if gotBazarr.ScaledToZero {
		t.Fatalf("expected bazarr ScaledToZero=false after scaling to 1")
	}
}
