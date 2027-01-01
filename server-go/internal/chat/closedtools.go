package chat

import (
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// The tools an administrator can turn off in Settings, which are off while
// the settings file of a Studio people sign in to is not read
// (settings.closedWhileUnread): the built-in tools, use_skill, and the
// custom tools extensions bring. Saved custom tools and MCP servers are in
// the settings file, so none are there to turn off.
func init() {
	settings.ToolsAdminsTurnOff = func() []string {
		names := []string{"use_skill"}
		for _, t := range builtinSpecs {
			names = append(names, t.Name)
		}
		if m := Default; m != nil && m.Ext != nil {
			for _, t := range customToolSpecs(settings.Effective{}, m.Ext) {
				names = append(names, t.Name)
			}
		}
		return names
	}
}
