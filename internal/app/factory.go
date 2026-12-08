package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/nuulab/goflow/pkg/factory"
	"github.com/nuulab/goflow/pkg/factory/pgstore"
)

// openFactory starts the software factory on the app's workflow engine,
// gateway and Connect manager, with records under .goflow/factory.
// GOFLOW_FACTORY=off disables it; GOFLOW_FACTORY_DIR moves its state;
// GOFLOW_FACTORY_MODEL sets the default model spec for projects;
// GOFLOW_FACTORY_DATABASE_URL keeps records in PostgreSQL (pkg/factory/pgstore)
// instead of files, so several server processes can share missions.
func (a *App) openFactory() (*factory.Factory, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GOFLOW_FACTORY"))) {
	case "off", "none", "disabled", "false", "0":
		return nil, nil
	}
	dir := os.Getenv("GOFLOW_FACTORY_DIR")
	if dir == "" {
		dir = filepath.Join(".goflow", "factory")
	}
	var store factory.Store
	closeStore := func() {}
	if url := strings.TrimSpace(os.Getenv("GOFLOW_FACTORY_DATABASE_URL")); url != "" {
		pg, err := pgstore.Open(context.Background(), url, pgstore.Options{})
		if err != nil {
			return nil, err
		}
		store, closeStore = pg, pg.Close
	} else {
		fs, err := factory.NewFileStore(filepath.Join(dir, "store"))
		if err != nil {
			return nil, err
		}
		store = fs
	}
	f, err := factory.New(factory.Config{
		Store:           store,
		Engine:          a.Engine,
		Gateway:         a.Gateway,
		Model:           os.Getenv("GOFLOW_FACTORY_MODEL"),
		WorkspaceRoot:   filepath.Join(dir, "workspaces"),
		KeyPath:         filepath.Join(dir, "receipt.ed25519"),
		Connect:         a.Connect,
		GitHubConnector: os.Getenv("GOFLOW_FACTORY_GITHUB_CONNECTOR"),
	})
	if err != nil {
		closeStore()
		return nil, err
	}
	if err := f.Start(context.Background()); err != nil {
		_ = f.Close()
		closeStore()
		return nil, err
	}
	a.factoryStoreClose = closeStore
	return f, nil
}
