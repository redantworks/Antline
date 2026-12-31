package runner

import "github.com/redantworks/antline/internal/domain"

// The install recipes: the only things the installer can fetch. Each pins one
// official release artifact per architecture by size and digest. Raising a
// version means taking the new digests from the vendor's release metadata.

type artifact struct {
	url  string
	size int64
	hash string // "sha256:<hex>" or "sha512:<hex>"
}

type recipe struct {
	version      string
	source       string // the vendor's install documentation
	manual       string // what to run by hand where the recipe does not apply
	verification string
	redirects    []string            // other hosts the download may be redirected to
	archive      bool                // tar.gz; otherwise the artifact is the program
	member       string              // the only archive file to keep, renamed to bin; "" = all
	bin          string              // the program, relative to the version directory
	artifacts    map[string]artifact // by GOARCH
}

const (
	claudeURL = "https://downloads.claude.ai/claude-code-releases/2.1.358/"
	codexURL  = "https://github.com/openai/codex/releases/download/rust-v0.177.3/"
	openURL   = "https://registry.npmjs.org/@opencode/"
	museURL   = "https://lookaside.facebook.com/lookaside/muse/download/?channel=muse&version=1.5.5-R11585.1&file="
	agyURL    = "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.7-6098544143237120/"
)

var recipes = map[domain.CLIName]recipe{
	domain.CLIClaude: {
		version: "2.1.358", bin: "claude",
		source:       "https://code.claude.com/docs/en/setup",
		manual:       "curl -fsSL https://claude.ai/install.sh | bash",
		verification: "SHA-256 from Anthropic's GPG-signed release manifest",
		artifacts: map[string]artifact{
			"amd64": {claudeURL + "linux-x64/claude", 326460080, "sha256:b4867406bbf4053e627d466a46dde08b509962e4f0cd240deefc08ed440617d5"},
			"arm64": {claudeURL + "linux-arm64/claude", 350676552, "sha256:8e28298e689f84b8fbe66f09ecf9acade601a50383a2bf4631bb33dd1c21c401"},
		},
	},
	domain.CLICodex: {
		version: "0.177.3", bin: "bin/codex", archive: true,
		source:       "https://github.com/openai/codex",
		manual:       "curl -fsSL https://chatgpt.com/codex/install.sh | sh",
		verification: "SHA-256 from the release's codex-package_SHA256SUMS",
		redirects:    []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com"},
		artifacts: map[string]artifact{
			"amd64": {codexURL + "codex-package-x86_64-unknown-linux-musl.tar.gz", 191809423, "sha256:385ad23ba6e5c83fecd3dba8e01f03b1aa3f86d183e0828a0e7af8699f0db850"},
			"arm64": {codexURL + "codex-package-aarch64-unknown-linux-musl.tar.gz", 193788916, "sha256:a2cc80cb84f729216d0c52304acb358cde6f0899b15306bbc81e995ecee55002"},
		},
	},
	domain.CLIOpenCode: {
		// The registry tarball of the platform package is unpacked directly, so
		// no package manager and no install script runs. The baseline x64 build
		// also runs on processors without AVX2.
		version: "2.5.1", bin: "opencode", archive: true, member: "package/bin/opencode",
		source:       "https://opencode.ai/docs/",
		manual:       "curl -fsSL https://opencode.ai/v2/install | bash",
		verification: "SHA-512 integrity published by the npm registry",
		artifacts: map[string]artifact{
			"amd64": {openURL + "cli-linux-x64-baseline/-/cli-linux-x64-baseline-2.5.1.tgz", 133651885, "sha512:271c5fba955bec4f57c16464bcbf17332f75f28d0db810f2a199c481a05ba63acd88e1baaf1e3e40dcb235bfa241b151c2e34818d2c20d5ceb4fab1543af02be"},
			"arm64": {openURL + "cli-linux-arm64/-/cli-linux-arm64-2.5.1.tgz", 131421417, "sha512:d8267457415de5b7b80752be7a1f41f1421283e2f189f5e5c2c88e306082819b3061ea95acf2eeed76d7034f96624fec0000bab327547abf18271a04249c0ca4"},
		},
	},
	domain.CLIMuse: {
		// The program itself, not Meta's launcher script, which updates itself.
		version: "1.5.5-R11585.1", bin: "muse",
		source:       "https://dev.meta.ai/install.sh",
		manual:       "curl -fsSL https://dev.meta.ai/install.sh | bash",
		verification: "SHA-256 from Meta's release manifest (unsigned)",
		artifacts: map[string]artifact{
			"amd64": {museURL + "muse-x86-linux", 562870904, "sha256:cd34211ca3e22a1847108c0ea2631a54f5e682b5c4ccda2312443685cde409af"},
			"arm64": {museURL + "muse-aarch64-linux", 501273992, "sha256:ca1f71034563d1542d8a0d3a78cf1f2ecc1aa9342fa2976de66de3f04e102a13"},
		},
	},
	domain.CLIAgy: {
		version: "1.6.7", bin: "agy", archive: true, member: "antigravity",
		source:       "https://antigravity.google/docs/cli/install",
		manual:       "curl -fsSL https://antigravity.google/cli/install.sh | bash",
		verification: "SHA-512 from Google's release manifest (unsigned)",
		artifacts: map[string]artifact{
			"amd64": {agyURL + "linux-x64/cli_linux_x64.tar.gz", 134345772, "sha512:2de21550d8eebf98b21e7c5bbb430dadece3dc66a1ae021cab3feeab2fe42b76fc5729f446f4d7158f645225034b78465dcbdbcda4b7cab20500744de58fba6b"},
			"arm64": {agyURL + "linux-arm/cli_linux_arm64.tar.gz", 123202706, "sha512:07912ba513449f8804faf28dccf258482a104121f1c661f517f61dba1518533abcccef3451ef7b0463648a7260745ef2f088964a1c2de82d9727aacbab57eddd"},
		},
	},
}
