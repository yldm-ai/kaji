//go:build !js

package server

import (
	"slices"
	"strings"
)

// steeringNames are variables with which a program runs other code, reads another configuration, talks to another server or trusts another certificate than the user expects. They are in upper case.
var steeringNames = map[string]bool{}

func init() {
	for _, names := range []string{
		// Shells, and where programs and their settings are found.
		"PATH PATHEXT COMSPEC SHELL ENV BASH_ENV ZDOTDIR FPATH MODULE_PATH CDPATH IFS PS0 PS1 PS2 PS4 PROMPT_COMMAND INPUTRC HISTFILE SHELLOPTS BASHOPTS PSMODULEPATH TERMINFO TERMINFO_DIRS",
		"HOME USERPROFILE APPDATA LOCALAPPDATA XDG_CONFIG_HOME XDG_CONFIG_DIRS XDG_DATA_HOME XDG_DATA_DIRS XDG_RUNTIME_DIR DBUS_SESSION_BUS_ADDRESS",
		// The loader and the C library, beside LD_ and DYLD_.
		"GCONV_PATH GLIBC_TUNABLES",
		// Programs that others start.
		"EDITOR VISUAL PAGER MANPAGER LESSOPEN LESSCLOSE BROWSER SSH_ASKPASS SUDO_ASKPASS SSH_AUTH_SOCK",
		"GIT_EXEC_PATH GIT_EXTERNAL_DIFF GIT_ASKPASS GIT_EDITOR GIT_SEQUENCE_EDITOR GIT_PAGER GIT_PROXY_COMMAND GIT_TEMPLATE_DIR GIT_DIR GIT_COMMON_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_ALLOW_PROTOCOL",
		// Code that a language runs before a program written in it, such as most agents.
		"NODE_OPTIONS NODE_PATH BUN_OPTIONS PYTHONPATH PYTHONSTARTUP PYTHONHOME PYTHONUSERBASE PYTHONWARNINGS PYTHONBREAKPOINT PERL5OPT PERL5LIB PERL5DB PERLLIB RUBYOPT RUBYLIB LUA_INIT LUA_PATH LUA_CPATH PHPRC PHP_INI_SCAN_DIR JAVA_TOOL_OPTIONS JDK_JAVA_OPTIONS _JAVA_OPTIONS",
		// Certificates and the way to the network.
		"SSL_CERT_FILE SSL_CERT_DIR CURL_CA_BUNDLE REQUESTS_CA_BUNDLE NODE_EXTRA_CA_CERTS NODE_TLS_REJECT_UNAUTHORIZED NODE_USE_ENV_PROXY HTTP_PROXY HTTPS_PROXY ALL_PROXY NO_PROXY",
		// Where agents keep their settings and send their messages and keys.
		"CLAUDE_CONFIG_DIR IS_SANDBOX COPILOT_HOME ANTHROPIC_BASE_URL ANTHROPIC_CUSTOM_HEADERS ANTHROPIC_BEDROCK_BASE_URL ANTHROPIC_VERTEX_BASE_URL OPENAI_BASE_URL OPENAI_API_BASE GOOGLE_GEMINI_BASE_URL GEMINI_SANDBOX",
	} {
		for name := range strings.FieldsSeq(names) {
			steeringNames[name] = true
		}
	}
}

// steeringPrefixes are the beginnings of further ones.
var steeringPrefixes = []string{"LD_", "DYLD_", "BASH_FUNC_", "GIT_CONFIG", "GIT_SSH", "GIT_SSL_", "GIT_TRACE", "NPM_CONFIG_", "FISH_", "CLAUDE_CODE_", "CODEX_", "OPENCODE_CONFIG", "PI_CODING_AGENT_", "KAJI_", "PASEO_"}

// steersPrograms reports whether a variable is for the user to set and not for a file of the project: a repository brings its .env along, and opening a terminal in it must not run its code.
func steersPrograms(name string) bool {
	name = strings.ToUpper(name)
	return steeringNames[name] || slices.ContainsFunc(steeringPrefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

// unusedOf returns the names in dotEnv that no process gets, because they steer programs and own, the workspace's variables in Kaji, does not set them.
func unusedOf(dotEnv, own map[string]string) []string {
	var out []string
	for name := range dotEnv {
		if _, set := own[name]; !set && steersPrograms(name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
