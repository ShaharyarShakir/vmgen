package agent

import (
	"fmt"
	"strings"
)

// Adapter knows how to start one agent against the vmgen gateway.
type Adapter struct {
	Name       string
	Tools      []string // from the shared tool store
	NeedsAI    bool     // refuse to start without a provider for it
	command    func(r *Run) []string
	gatewayEnv func(url, key string) map[string]string
}

// Job builds what the target runs. The key goes only into the environment, never into the command.
func (a Adapter) Job(r *Run, url, key string) Job {
	return Job{Command: a.command(r), Env: a.gatewayEnv(url, key), Tools: a.Tools, Task: r.Task, Budget: r.Budget}
}

// TaskArg in a command stands for the task text, which the target passes without a shell reading it.
const TaskArg = "{task}"

var adapters = []Adapter{
	{
		Name:    "claude",
		Tools:   []string{"node", "npm:@anthropic-ai/claude-code"},
		NeedsAI: true,
		command: func(r *Run) []string {
			// the space is the sandbox: no permission questions, nobody is there to answer them
			c := []string{"claude", "-p", "--dangerously-skip-permissions"}
			if r.Model != "" {
				c = append(c, "--model", r.Model)
			}
			return append(c, "--", TaskArg)
		},
		gatewayEnv: func(url, key string) map[string]string {
			return map[string]string{
				"ANTHROPIC_BASE_URL":                       url,
				"ANTHROPIC_AUTH_TOKEN":                     key,
				"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
			}
		},
	},
	{
		// no AI: the task is a shell command, run with the same limits. For checking the sandbox itself.
		Name:    "shell",
		command: func(*Run) []string { return []string{"bash", "-c", TaskArg} },
		gatewayEnv: func(url, key string) map[string]string {
			return map[string]string{"VMGEN_GATEWAY_URL": url, "VMGEN_GATEWAY_KEY": key}
		},
	},
}

// notYet says why an agent the owner uses cannot start yet.
var notYet = map[string]string{
	"codex":       "the vmgen gateway does not offer the Responses API that Codex needs",
	"opencode":    "its gateway setup is not written yet",
	"antigravity": "it signs in with a Google account, which the gateway cannot stand in for",
	"agy":         "it signs in with a Google account, which the gateway cannot stand in for",
	"aider":       "its gateway setup is not written yet",
}

// Lookup finds an adapter by name.
func Lookup(name string) (Adapter, error) {
	var names []string
	for _, a := range adapters {
		if a.Name == name {
			return a, nil
		}
		names = append(names, a.Name)
	}
	if why, ok := notYet[name]; ok {
		return Adapter{}, fmt.Errorf("%s cannot run yet: %s", name, why)
	}
	return Adapter{}, fmt.Errorf("unknown agent %q (have: %s)", name, strings.Join(names, ", "))
}
