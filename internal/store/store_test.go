package store

import (
	"testing"
	"time"

	"github.com/aryanmaurya1/kluster/internal/model"
)

func intPtr(v int) *int {
	return &v
}

func TestStoreSnapshotSortingDeduplicationAndStatusPreservation(t *testing.T) {
	s := New()
	s.SetClusterName("lab-k8s")
	s.SetNodeCount(2)

	// Multi-rule ingress replacement test
	s.ReplaceResourceApps("ingress/arr/arr", []model.App{
		{
			ID:        "ingress/arr/arr/jellyfin",
			Name:      "Jellyfin",
			URL:       "https://jellyfin.lab.local",
			Group:     "Media & Apps",
			Source:    model.SourceIngress,
			Namespace: "arr",
		},
		{
			ID:        "ingress/arr/arr/immich",
			Name:      "Immich",
			URL:       "https://immich.lab.local",
			Group:     "Media & Apps",
			Order:     intPtr(1),
			Source:    model.SourceIngress,
			Namespace: "arr",
		},
	})

	// Ingress + NodePort Service pointing to same ServiceKey should deduplicate the NodePort Service.
	s.UpsertK8sApp(model.App{
		ID:         "ingress/kube-system/vmpire",
		Name:       "VMpire",
		URL:        "http://vmpire.lab.local",
		ServiceKey: "kube-system/vmpire",
		Group:      "Infrastructure",
		Source:     model.SourceIngress,
		Namespace:  "kube-system",
	})
	s.UpsertK8sApp(model.App{
		ID:         "service/kube-system/vmpire",
		Name:       "VMpire",
		URL:        "http://uno.lab.local:30182",
		ServiceKey: "kube-system/vmpire",
		Group:      "Infrastructure",
		Source:     model.SourceService,
		Namespace:  "kube-system",
	})

	s.UpsertK8sApp(model.App{
		ID:        "service/longhorn-system/longhorn",
		Name:      "Longhorn",
		URL:       "http://uno.lab.local:31044",
		Group:     "Infrastructure",
		Source:    model.SourceService,
		Namespace: "longhorn-system",
	})

	s.SetStaticConfig(
		[]model.App{
			{
				ID:    "static/router",
				Name:  "Router",
				URL:   "http://dlinkrouter.local",
				Group: "Infrastructure",
				Order: intPtr(0),
			},
		},
		[]model.BookmarkGroup{
			{
				Group: "Homelab",
				Items: []model.BookmarkItem{
					{Name: "Kubernetes docs", URL: "https://kubernetes.io/docs/"},
				},
			},
		},
	)

	if changed := s.UpdateAppHealth("ingress/arr/arr/immich", model.StatusUp, 12); !changed {
		t.Fatal("expected initial status update to report changed=true")
	}
	if changed := s.UpdateAppHealth("ingress/arr/arr/immich", model.StatusUp, 10); changed {
		t.Fatal("expected duplicate status update to report changed=false")
	}

	snap := s.Snapshot()
	if len(snap.Apps) != 5 {
		t.Fatalf("expected 5 deduplicated apps, got %d: %+v", len(snap.Apps), snap.Apps)
	}
	if snap.Summary.ClusterName != "lab-k8s" || snap.Summary.NodeCount != 2 || snap.Summary.OnlineApps != 1 {
		t.Fatalf("unexpected summary: %+v", snap.Summary)
	}

	// Expected order:
	// Infrastructure: Router (order 0), Longhorn, VMpire (Ingress)
	// Media & Apps: Immich (order 1), Jellyfin
	wantOrder := []string{
		"static/router",
		"service/longhorn-system/longhorn",
		"ingress/kube-system/vmpire",
		"ingress/arr/arr/immich",
		"ingress/arr/arr/jellyfin",
	}
	for i, wantID := range wantOrder {
		if snap.Apps[i].ID != wantID {
			t.Fatalf("index %d: expected %q, got %q", i, wantID, snap.Apps[i].ID)
		}
	}

	if snap.Apps[3].Status != model.StatusUp || snap.Apps[3].LatencyMs != 10 {
		t.Fatalf("expected Immich status up (10ms), got %+v", snap.Apps[3])
	}

	// Removing one rule from multi-rule ingress should remove jellyfin while keeping immich.
	s.ReplaceResourceApps("ingress/arr/arr", []model.App{
		{
			ID:        "ingress/arr/arr/immich",
			Name:      "Immich",
			URL:       "https://immich.lab.local",
			Group:     "Media & Apps",
			Order:     intPtr(1),
			Source:    model.SourceIngress,
			Namespace: "arr",
		},
	})
	if len(s.Snapshot().Apps) != 4 {
		t.Fatalf("expected 4 apps after removing rule, got %d", len(s.Snapshot().Apps))
	}
}

func TestStoreSubscribe(t *testing.T) {
	s := New()
	ch, unsubscribe := s.Subscribe()
	defer unsubscribe()

	s.UpsertK8sApp(model.App{
		ID:     "default/app",
		Name:   "App",
		URL:    "https://app.lab.local",
		Group:  "default",
		Source: model.SourceIngress,
	})

	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for store notification")
	}
}
