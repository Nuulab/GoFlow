// Command goflow-desktop is the GoFlow Factory desktop app: a Wails v2 shell
// around the console UI.
//
//   - The web view loads the console UI (pkg/console, built from ui/) from
//     the shell itself; there is no local network listener.
//   - The factory token lives only in the OS keychain. Every /api call from
//     the web view goes through the shell, which adds the token, so the web
//     view never holds it.
//   - "Needs you" items (a t3 review, a blocked mission) raise native
//     notifications.
//
// Build it with the Wails CLI (see README.md): `wails build`.
package main

import (
	"context"
	"log"
	"net/http"

	"github.com/nuulab/goflow/desktop/internal/shell"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type app struct {
	session *shell.Session
	stop    context.CancelFunc
}

func (a *app) startup(ctx context.Context) {
	if err := runtime.InitializeNotifications(ctx); err != nil {
		log.Printf("notifications: %v", err)
	} else if ok, err := runtime.RequestNotificationAuthorization(ctx); err != nil || !ok {
		log.Printf("notifications not authorized: %v", err)
	}
	wctx, stop := context.WithCancel(ctx)
	a.stop = stop
	w := &shell.Watcher{
		Session: a.session,
		Notifier: shell.NotifierFunc(func(id, title, body string) error {
			return runtime.SendNotification(ctx, runtime.NotificationOptions{ID: id, Title: title, Body: body})
		}),
		Client: &http.Client{},
	}
	go w.Run(wctx)
}

func (a *app) shutdown(ctx context.Context) {
	if a.stop != nil {
		a.stop()
	}
	runtime.CleanupNotifications(ctx)
}

func main() {
	session := shell.NewSession(shell.SystemKeychain{}, shell.DefaultConfigPath(), nil)
	a := &app{session: session}
	err := wails.Run(&options.App{
		Title:     "GoFlow Factory",
		Width:     1360,
		Height:    880,
		MinWidth:  960,
		MinHeight: 640,
		AssetServer: &assetserver.Options{
			Handler: shell.Handler(session),
		},
		OnStartup:  a.startup,
		OnShutdown: a.shutdown,
	})
	if err != nil {
		log.Fatal(err)
	}
}
