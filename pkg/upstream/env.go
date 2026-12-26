package upstream

import (
	"os"
	"slices"
	"strings"
)

// nodeEnv is the list behind NodeEnv. It names each variable: a pattern such as npm_config_* would also match the
// npm settings that hold access tokens.
var nodeEnv = []string{
	// where programs, the user's files and temporary files are
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TMP", "TEMP", "XDG_CACHE_HOME", "XDG_CONFIG_HOME",
	// the same on Windows
	"PATHEXT", "ComSpec", "SystemRoot", "SystemDrive", "windir", "USERPROFILE", "HOMEDRIVE", "HOMEPATH",
	"APPDATA", "LOCALAPPDATA", "ProgramData", "ProgramFiles", "ProgramFiles(x86)",
	// locale
	"LANG", "LANGUAGE", "LC_ALL", "LC_CTYPE", "LC_COLLATE", "LC_MESSAGES", "LC_MONETARY", "LC_NUMERIC", "LC_TIME", "TZ",
	// network: proxies and certificates
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR",
	// Node.js and npm
	"NODE_OPTIONS", "NODE_PATH", "NODE_EXTRA_CA_CERTS", "NODE_USE_ENV_PROXY", "NODE_USE_SYSTEM_CA",
	"npm_config_registry", "npm_config_cache", "npm_config_prefix", "npm_config_userconfig", "npm_config_globalconfig",
	"npm_config_proxy", "npm_config_https_proxy", "npm_config_noproxy", "npm_config_cafile",
}

// NodeEnv is the PassEnv for a server that runs through npx: the variables that Node.js, npm and their downloads
// need, and nothing else the host has, such as access tokens. Append the names that one server needs in addition.
// Proxy variables are on the list, and a proxy address can contain a password.
func NodeEnv() []string { return slices.Clone(nodeEnv) }

// BunEnv is NodeEnv for a server that runs through bunx: also the variables that say where Bun and its cache are. Bun
// reads the npm registry, proxy and certificate settings of NodeEnv. BUN_CONFIG_TOKEN, a registry token, is not on
// the list, and neither is BUN_CONFIG_REGISTRY, whose address is documented to take a password.
func BunEnv() []string { return append(NodeEnv(), "BUN_INSTALL", "BUN_INSTALL_CACHE_DIR") }

// environment is what the entry's child process gets, as os/exec takes it: nil means everything the host has.
func (e Entry) environment() []string {
	if e.PassEnv == nil {
		return nil
	}
	return passed(os.Environ(), e.PassEnv)
}

// passed keeps the NAME=value pairs whose name is listed, without regard to case. It never returns nil, which
// os/exec would take for "everything".
func passed(environ, names []string) []string {
	out := []string{}
	for _, pair := range environ {
		name, _, _ := strings.Cut(pair, "=")
		if slices.ContainsFunc(names, func(listed string) bool { return strings.EqualFold(listed, name) }) {
			out = append(out, pair)
		}
	}
	return out
}
