package testkit_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/scotthaleen/go-app"
	"github.com/scotthaleen/go-toolbelt/httpserver"
	"github.com/scotthaleen/go-toolbelt/testkit"
)

func TestHTTPServer(t *testing.T) {
	testkit.TestComponent(t, func() app.Provider {
		return httpserver.New(httpserver.Config{Addr: "127.0.0.1:0"}, http.NewServeMux())
	}, testkit.WithLeakCheck())
}

func TestContract(t *testing.T) {
	var open bool
	checks := 0
	testkit.TestComponent(t, func() app.Provider {
		return app.NewComponent(app.WithOnStart(func(ctx context.Context) error {
			open = app.MustGet[bool](ctx)
			return nil
		}), app.WithOnStop(func(context.Context) error { open = false; return nil }))
	}, testkit.WithDependencies(app.WithDependency(true)), testkit.WithReleased(func(t *testing.T, _ app.Provider) {
		checks++
		if open {
			t.Error("resource still open")
		}
	}))
	if checks != 3 {
		t.Fatal(checks)
	}
}
