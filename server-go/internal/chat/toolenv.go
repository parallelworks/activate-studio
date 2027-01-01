package chat

import "github.com/parallelworks/activate-studio/server-go/internal/platform"

// toolEnv is env less the Studio's secrets, for a custom tool: any
// variable with a secret word in its name. What the tool can read on disk
// is unchanged; docs/ACCESS-CONTROL.md says what that is.
func toolEnv(env []string) []string {
	return platform.WithoutSecrets(env)
}
