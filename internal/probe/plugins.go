package probe

import (
	"context"
	"time"
)

// WaitForPlugins returns a function for Check.Plugins that asks for one plugin
// after the other and waits for those that may come soon. All of a check
// together wait no longer than most: what comes later counts the next time.
func WaitForPlugins(ctx context.Context, most time.Duration, ask func(Plugin) (files PluginFiles, wait bool, err error)) func([]Plugin) map[Plugin]PluginFiles {
	known, left := map[Plugin]PluginFiles{}, most
	return func(list []Plugin) map[Plugin]PluginFiles {
		out := map[Plugin]PluginFiles{}
		for {
			open := []Plugin{}
			for _, p := range list {
				if files, ok := known[p]; ok {
					out[p] = files
					continue
				}
				files, wait, err := ask(p)
				if err != nil {
					return out
				}
				if wait {
					open = append(open, p)
					continue
				}
				known[p], out[p] = files, files
			}
			if list = open; len(list) == 0 || left <= 0 {
				return out
			}
			const pause = 500 * time.Millisecond
			left -= pause
			select {
			case <-ctx.Done():
				return out
			case <-time.After(pause):
			}
		}
	}
}
