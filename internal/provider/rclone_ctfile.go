package provider

import (
	"context"
	"errors"
	"net/http"
	"sync"
)

type CtFileOptions struct {
	Session      string
	CloudType    string
	RootFolderID string
	APIBaseURL   string
	RateLimitQPS float64
	HTTPClient   *http.Client
	Pacer        *AdaptivePacer
}

type CtFileOpener func(context.Context, CtFileOptions) (Backend, error)

var ctFileRegistration struct {
	sync.RWMutex
	open CtFileOpener
}

func RegisterCtFileOpener(open CtFileOpener) {
	ctFileRegistration.Lock()
	defer ctFileRegistration.Unlock()
	ctFileRegistration.open = open
}

func getCtFileOpener() CtFileOpener {
	ctFileRegistration.RLock()
	defer ctFileRegistration.RUnlock()
	return ctFileRegistration.open
}

func openCtFile(ctx context.Context, config map[string]string, proxy string, insecure bool, pacer *AdaptivePacer) (Backend, error) {
	open := getCtFileOpener()
	if open == nil {
		return nil, errors.New("ctfile backend opener is not registered")
	}
	return openCtFileWithOpener(ctx, config, proxy, insecure, pacer, open)
}

func openCtFileWithOpener(ctx context.Context, config map[string]string, proxy string, insecure bool, pacer *AdaptivePacer, open CtFileOpener) (Backend, error) {
	if open == nil {
		return nil, errors.New("ctfile backend opener is not registered")
	}
	httpClient, err := NewHTTPClient(proxy, insecure, 0)
	if err != nil {
		return nil, err
	}
	qps := 0.0
	if pacer != nil {
		qps = pacer.BaseQPS()
	}
	backend, err := open(ctx, CtFileOptions{
		Session:      config["session"],
		CloudType:    config["cloud_type"],
		RootFolderID: config["root_folder_id"],
		APIBaseURL:   config["base_url"],
		HTTPClient:   httpClient,
		RateLimitQPS: qps,
		Pacer:        pacer,
	})
	if err != nil {
		httpClient.CloseIdleConnections()
	}
	return backend, err
}

type rootScopedCtFileBackend struct {
	*rootScopedBackend
}

func (b *rootScopedCtFileBackend) Copy(ctx context.Context, srcPath, dstDir string) error {
	copier, ok := b.inner.(DirectoryCopier)
	if !ok {
		return ErrUnsupported
	}
	return copier.Copy(ctx, b.prefix(srcPath), b.prefix(dstDir))
}
