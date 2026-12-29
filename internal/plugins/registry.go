// Package plugins is the compile-time registry. No bundle can provide a handler.
package plugins

import (
	"easydeploy/internal/plugins/helm"
	"easydeploy/internal/plugins/kubernetes"
	"easydeploy/internal/plugins/mysql"
	"easydeploy/pkg/plugin"
	"fmt"
	"io"
)

var factories = map[string]func() plugin.Handler{
	"helm":       helm.New,
	"kubernetes": kubernetes.New,
	"mysql":      mysql.New,
}

func Known(name string) bool { return factories[name] != nil }

func Serve(name string, in io.Reader, out io.Writer) error {
	newHandler := factories[name]
	if newHandler == nil {
		return fmt.Errorf("unknown plugin %q", name)
	}
	return plugin.Serve(in, out, newHandler())
}
