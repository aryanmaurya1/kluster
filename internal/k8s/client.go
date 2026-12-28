package k8s

import (
	"fmt"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Clients bundles typed and dynamic Kubernetes clientsets.
type Clients struct {
	Typed   kubernetes.Interface
	Dynamic dynamic.Interface
}

// NewClients initializes Kubernetes clients using in-cluster config first,
// falling back to local kubeconfig (KUBECONFIG / ~/.kube/config) for local dev.
func NewClients() (*Clients, error) {
	cfg, err := loadRESTConfig()
	if err != nil {
		return nil, err
	}

	typed, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create typed kubernetes client: %w", err)
	}

	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create dynamic kubernetes client: %w", err)
	}

	return &Clients{
		Typed:   typed,
		Dynamic: dyn,
	}, nil
}

func loadRESTConfig() (*rest.Config, error) {
	cfg, err := rest.InClusterConfig()
	if err == nil {
		return cfg, nil
	}

	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	kubeConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, &clientcmd.ConfigOverrides{})
	localCfg, localErr := kubeConfig.ClientConfig()
	if localErr != nil {
		return nil, fmt.Errorf("load kubernetes config (in-cluster: %v; kubeconfig: %w)", err, localErr)
	}
	return localCfg, nil
}
