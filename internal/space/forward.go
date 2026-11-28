package space

import "os"

// Your ssh-agent can sign for every server you have a key on, so nothing forwards it unless asked:
// a space needs "vmgen space git NAME agent on"; one hub session needs VMGEN_FORWARD_AGENT=1.

// AgentForwardWanted reports whether this run asked for ssh-agent forwarding into the hub.
func AgentForwardWanted() bool {
	return os.Getenv("VMGEN_FORWARD_AGENT") == "1" && os.Getenv("SSH_AUTH_SOCK") != ""
}

// AgentArgs is the ssh flag for the choice above. "-a" also overrides a "ForwardAgent yes" in ~/.ssh/config.
func AgentArgs() []string {
	if AgentForwardWanted() {
		return []string{"-A"}
	}
	return []string{"-a"}
}

// RunDirScript prepares /run/vmgen/NAME in the hub (the folder shared with one space): owned by the hub's
// ssh user, writable by nobody else. NAME must already be a validated space name.
func RunDirScript(name string) string {
	d := "/run/vmgen/" + name
	return "mkdir -p " + d + " && chown \"${SUDO_USER:-root}\" " + d + " && chmod 755 " + d
}
