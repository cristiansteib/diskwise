package rules

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"diskwise/internal/scan"
)

// Risk says how much losing something costs.
type Risk int

const (
	Safe    Risk = iota // comes back by itself, nobody notices
	Rebuild             // comes back, after a download or a build
	Careful             // may hold the only copy of something
	Manual              // clean it with its own tool
	Keep                // do not remove
)

func (r Risk) String() string {
	return [...]string{"safe", "rebuild", "careful", "by hand", "keep"}[r]
}

// Info is the hint shown to the user.
type Info struct {
	Title string
	What  string // what it is
	Lose  string // what happens if it is gone
	Back  string // how to get it back, or how to clean it properly
	Risk  Risk
	Again Again
}

// Rule finds one kind of thing at known places.
type Rule struct {
	Info
	Paths   []string              // globs; "~" is the user's home
	Env     string                // variable that moves this cache somewhere else
	MinDays int                   // only when untouched for this long
	Whole   bool                  // remove the folder itself, not only its contents
	Shared  bool                  // clean it even while a program has files open in it
	Purge   bool                  // delete for good even though it is Careful (the trash)
	Match   func(*scan.Node) bool // extra test on what is inside
	General bool                  // covers what no other rule knows
	Cmd     []string              // clean with this command instead of deleting
}

const auto = "Nothing to do: it is created again on next use."

var derivedData = Info{"Xcode build folder", "Build output that xcodebuild wrote to a folder of its own (-derivedDataPath).", "The next build with this folder starts from zero. A build that runs now fails.", "Run the build again.", Rebuild, Build}

// isDerivedData recognizes Xcode build output by its structure, because its
// folder can have any name.
func isDerivedData(n *scan.Node) bool {
	if n.Child("Build") == nil {
		return false
	}
	for _, c := range n.Children {
		switch {
		case strings.HasSuffix(c.Name, ".noindex"):
		case c.Name == "Build", c.Name == "Logs", c.Name == "SourcePackages", c.Name == "SDKExplicitPrecompiledModules",
			c.Name == "TestResults", c.Name == "Index", c.Name == "ModuleCache", c.Name == "TextIndex", c.Name == "info.plist":
		default:
			return false // something that Xcode did not put here
		}
	}
	for _, name := range []string{"ModuleCache.noindex", "Index.noindex", "CompilationCache.noindex", "SDKStatCaches.noindex"} {
		if n.Child(name) != nil {
			return true
		}
	}
	return false
}

// taggedCache is any folder that its own program marked as a cache with a
// CACHEDIR.TAG file. See https://bford.info/cachedir/
var taggedCache = Info{"Marked as cache", "A folder that the program which made it marked as a cache (CACHEDIR.TAG).", "The program fills it again. This may need a build or a download.", auto, Rebuild, Both}

var goBuildCache = Info{"Go build cache", "Compiled Go packages and test results.", "The next Go build is slower, once.", auto, Safe, Build}

var gradleCaches = Info{"Gradle caches", "Dependencies and build outputs shared by Gradle projects.", "The next Android or JVM build is slow, once.", auto, Rebuild, Both}

// byStructure recognizes caches at any place, by what is inside.
func byStructure(n *scan.Node) (Info, bool) {
	switch {
	case isDerivedData(n):
		return derivedData, true
	case n.Child("00") != nil && n.Child("ff") != nil && isGoCache(n):
		return goBuildCache, true
	case n.Child("modules-2") != nil && n.Child("jars-9") != nil:
		return gradleCaches, true
	}
	return Info{}, false
}

// isGoCache looks for the README that Go writes. The folder names alone are
// not enough: backup tools use the same ones.
func isGoCache(n *scan.Node) bool {
	b, err := os.ReadFile(filepath.Join(n.Path(), "README"))
	return err == nil && strings.Contains(string(b), "Go build system")
}

// movedCache checks that a folder named by a variable is only that cache.
// People also point these variables at folders with files of their own.
func movedCache(env string, n *scan.Node) bool {
	only := func(prefixes ...string) bool {
		for _, c := range n.Children {
			ok := false
			for _, p := range prefixes {
				ok = ok || strings.HasPrefix(c.Name, p)
			}
			if !ok {
				return false
			}
		}
		return len(n.Children) > 0
	}
	switch env {
	case "GOCACHE":
		return isGoCache(n)
	case "GOMODCACHE":
		return n.Child("cache") != nil && n.Child("cache").Child("download") != nil
	case "UV_CACHE_DIR":
		return n.Marks&scan.MarkCacheTag != 0
	case "PIP_CACHE_DIR":
		return only("http", "wheels", "selfcheck")
	case "HF_HUB_CACHE":
		return only("models--", "datasets--", "spaces--", "blobs", ".locks")
	case "HOMEBREW_CACHE":
		return n.Child("downloads") != nil
	}
	return false
}

// catalog is ordered: the first rule to claim a path wins.
var catalog = []Rule{
	{Info: Info{"Trash", "Files you already deleted.", "They are gone for good.", "Only from a backup.", Careful, Gone},
		Paths: []string{"~/.Trash", "~/.local/share/Trash"}, Purge: true, Shared: true},
	{Info: Info{"Recycle bin", "Files you already deleted.", "They are gone for good.", "Only from a backup.", Careful, Gone},
		Paths: []string{"{sys}/$Recycle.Bin"}, Purge: true, Cmd: []string{"powershell", "-NoProfile", "-Command", "Clear-RecycleBin -DriveLetter {drive} -Force -ErrorAction Stop"}},

	// JavaScript
	{Info: Info{"npm download cache", "Packages npm has downloaded.", "The next npm install downloads again.", auto, Safe, Download},
		Paths: []string{"~/AppData/Local/npm-cache/_cacache", "~/.npm/_cacache"}, Env: "npm_config_cache"},
	{Info: Info{"npx packages", "Tools that were run once with npx.", "npx downloads a tool again when you next run it. MCP servers started with npx need the network once.", auto, Safe, Download},
		Paths: []string{"~/AppData/Local/npm-cache/_npx", "~/.npm/_npx"}, Env: "npm_config_cache"},
	{Info: Info{"Yarn cache", "Packages Yarn has downloaded.", "The next yarn install downloads again.", auto, Safe, Download},
		Paths: []string{"~/AppData/Local/Yarn/Cache", "~/AppData/Local/Yarn/Berry/cache", "~/Library/Caches/Yarn", "~/.cache/yarn", "~/.yarn/berry/cache"}},
	{Info: Info{"pnpm store", "One shared copy of each package; projects hard-link to it.", "Existing projects keep working. New installs download again.", "Or remove only unused packages: pnpm store prune", Rebuild, Download},
		Paths: []string{"~/AppData/Local/pnpm/store", "~/Library/pnpm/store", "~/.local/share/pnpm/store"}},
	{Info: Info{"Bun cache", "Packages Bun has downloaded.", "The next bun install downloads again.", auto, Safe, Download},
		Paths: []string{"~/.bun/install/cache"}},
	{Info: Info{"Node version (nvm)", "One Node.js version installed by nvm, with its global packages.", "Projects pinned to this version stop until you reinstall it. Global npm packages of this version are lost.", "nvm install <version>", Careful, Download},
		Paths: []string{"~/AppData/Roaming/nvm/v*", "~/AppData/Local/nvm/v*", "~/.nvm/versions/node/*"}, Whole: true},
	{Info: Info{"node-gyp headers", "Node headers for compiling native modules.", "Downloaded again at the next native build.", auto, Safe, Download},
		Paths: []string{"~/AppData/Local/node-gyp/Cache", "~/Library/Caches/node-gyp", "~/.cache/node-gyp"}},
	{Info: Info{"Playwright browsers", "Browsers that Playwright downloads for tests.", "Browser tests fail until you install them again.", "npx playwright install", Rebuild, Download},
		Paths: playwright(), Whole: true},
	{Info: Info{"Browser automation profiles", "Browser profiles used by automation tools (Playwright MCP, DevTools MCP).", "Logins and cookies inside those automated browsers are lost. Your normal browser is not affected.", "Log in again in the automated browser.", Careful, Gone},
		Paths: []string{"~/Library/Caches/ms-playwright-mcp", "~/.cache/ms-playwright-mcp", "~/AppData/Local/ms-playwright-mcp", "~/Library/Caches/ms-playwright/mcp-*", "~/.cache/ms-playwright/mcp-*", "~/AppData/Local/ms-playwright/mcp-*", "~/.cache/chrome-devtools-mcp", "~/.cache/puppeteer"}, Whole: true},

	// Go, Rust, Python, JVM, others
	{Info: Info{"Go module cache", "Source of every Go module you have built with.", "The next build downloads modules again. Offline builds fail until then.", "go mod download", Rebuild, Download},
		Paths: []string{"~/go/pkg/mod"}, Env: "GOMODCACHE", Cmd: []string{"go", "clean", "-modcache"}},
	{Info: goBuildCache,
		Paths: []string{"~/AppData/Local/go-build", "~/Library/Caches/go-build", "~/.cache/go-build"}, Env: "GOCACHE"},
	{Info: Info{"golangci-lint cache", "Saved lint results.", "The next lint run is slower, once.", auto, Safe, Build},
		Paths: []string{"~/AppData/Local/golangci-lint", "~/Library/Caches/golangci-lint", "~/.cache/golangci-lint"}},
	{Info: Info{"Cargo registry", "Downloaded Rust crates and their unpacked source.", "The next cargo build downloads crates again.", auto, Rebuild, Download},
		Paths: []string{"~/.cargo/registry", "~/.cargo/git"}},
	{Info: Info{"Rust toolchain", "One Rust compiler version with its targets.", "Rust builds that need this toolchain fail until you reinstall it.", "rustup toolchain install <name>", Careful, Download},
		Paths: []string{"~/.rustup/toolchains/*"}, Whole: true},
	{Info: Info{"pip cache", "Python packages pip has downloaded or built.", "The next pip install is slower.", auto, Safe, Download},
		Paths: []string{"~/AppData/Local/pip/Cache", "~/Library/Caches/pip", "~/.cache/pip"}, Env: "PIP_CACHE_DIR"},
	{Info: Info{"uv cache", "Python packages and builds used by uv.", "The next uv sync downloads again. Existing environments keep working unless they use symlink mode.", auto, Safe, Download},
		Paths: []string{"~/AppData/Local/uv/cache", "~/.cache/uv"}, Env: "UV_CACHE_DIR"},
	{Info: gradleCaches,
		Paths: []string{"~/.gradle/caches", "~/.gradle/wrapper/dists", "~/.gradle/daemon"}},
	{Info: Info{"Maven repository", "Downloaded Java libraries, plus anything you installed locally with mvn install.", "Libraries download again. Locally installed artifacts must be built again.", "mvn install", Careful, Both},
		Paths: []string{"~/.m2/repository"}},
	{Info: Info{"CocoaPods cache", "Downloaded pods.", "The next pod install downloads again.", auto, Safe, Download},
		Paths: []string{"~/Library/Caches/CocoaPods"}},
	{Info: Info{"Swift package cache", "Downloaded Swift packages.", "The next build resolves packages again.", auto, Safe, Download},
		Paths: []string{"~/Library/Caches/org.swift.swiftpm"}},
	{Info: Info{"Dart and Flutter packages", "Downloaded pub packages.", "Run flutter pub get in a project before building it.", "flutter pub get", Rebuild, Download},
		Paths: []string{"~/AppData/Local/Pub/Cache/hosted", "~/.pub-cache/hosted"}},

	// Xcode and Android
	{Info: Info{"Xcode DerivedData", "Build output and indexes of Xcode projects.", "The next Xcode build and indexing are slow, once.", auto, Safe, Build},
		Paths: []string{"~/Library/Developer/Xcode/DerivedData"}},
	{Info: Info{"Xcode archives", "Builds you archived for the App Store, with their crash symbols.", "You can no longer read crash reports of those releases or re-upload them.", "Not possible unless the symbols are stored elsewhere.", Careful, Gone},
		Paths: []string{"~/Library/Developer/Xcode/Archives"}},
	{Info: Info{"Device support files", "Debug symbols copied from each iPhone and iOS version you connected.", "Copied again when you next connect the device. It takes a few minutes.", auto, Safe, Refill},
		Paths: []string{"~/Library/Developer/Xcode/iOS DeviceSupport", "~/Library/Developer/Xcode/watchOS DeviceSupport"}},
	{Info: Info{"Simulator devices", "Simulated iPhones with their installed apps and data.", "Apps and data inside the simulators are lost.", "Remove old ones: xcrun simctl delete unavailable", Manual, Gone},
		Paths: []string{"~/Library/Developer/CoreSimulator/Devices"}},
	{Info: Info{"Simulator system images", "iOS runtimes and caches for the simulator.", "Simulators do not start until you download the runtime again.", "xcrun simctl runtime list, then: xcrun simctl runtime delete <id>", Manual, Download},
		Paths: []string{"/Library/Developer/CoreSimulator"}},
	{Info: Info{"Simulator runtimes", "iOS, watchOS and other system versions that Xcode downloaded for the simulator.", "Simulators of that version do not start until you download it again.", "xcrun simctl runtime list, then: xcrun simctl runtime delete <id>", Manual, Download},
		Paths: []string{"/System/Library/AssetsV2/com_apple_MobileAsset_*SimulatorRuntime"}},
	{Info: derivedData, Paths: []string{"/private/tmp/*", "/private/tmp/*/*", "/tmp/*"}, Match: isDerivedData, Whole: true},
	{Info: Info{"Temporary folder", "Files that programs left in the shared temp folder.", "Programs that still use a file here fail. Anything you parked here is lost.", "Not possible. Look inside first.", Careful, Gone},
		Paths: []string{"/private/tmp/*", "/tmp/*"}, MinDays: 3, Whole: true},
	{Info: Info{"Android emulators", "Virtual Android phones and their data.", "Apps and data inside the emulators are lost.", "Delete them in Android Studio's Device Manager.", Manual, Gone},
		Paths: []string{"~/.android/avd"}},
	{Info: Info{"Android system images", "Android versions for the emulator.", "Emulators that use the image do not start.", "sdkmanager --uninstall <package>", Manual, Download},
		Paths: []string{"~/AppData/Local/Android/Sdk/system-images", "~/Library/Android/sdk/system-images", "~/Android/Sdk/system-images"}},

	// Containers, VMs, models
	{Info: Info{"Docker Desktop disk", "One virtual disk with all images, containers, volumes and build cache.", "Deleting the file loses every volume, databases included.", "Start Docker, then: docker system df, docker builder prune, docker image prune -a. The file shrinks afterwards.", Manual, Gone},
		Paths: []string{"~/AppData/Local/Docker/wsl", "~/.docker/desktop/vms", "~/Library/Containers/com.docker.docker/Data/vms", "/var/lib/docker"}},
	{Info: Info{"Colima virtual machine", "The Linux VM behind Colima, with Docker images and volumes.", "Every container, image and volume in it is lost.", "docker system prune inside it, or: colima delete", Manual, Gone},
		Paths: []string{"~/.colima/_lima", "~/.lima"}},
	{Info: Info{"Minikube", "A local Kubernetes cluster and its images.", "The cluster and everything deployed to it is lost.", "minikube delete --all --purge", Manual, Gone},
		Paths: []string{"~/.minikube"}},
	{Info: Info{"Ollama models", "AI models you pulled.", "Models must be downloaded again.", "ollama list, then: ollama rm <model>", Manual, Download},
		Paths: []string{"~/.ollama/models"}},
	{Info: Info{"Hugging Face cache", "Downloaded AI models and datasets.", "Downloaded again on next use. Large, and gated models need access again.", auto, Rebuild, Download},
		Paths: []string{"~/.cache/huggingface/hub", "~/.cache/huggingface/datasets"}, Env: "HF_HUB_CACHE"},

	// AI coding tools
	{Info: Info{"Code index temp files", "Files named .db.stage.* that codebase-memory writes while it builds an index. Old ones look like leftovers from interrupted runs.", "The finished .db indexes stay. Only a run in progress would fail.", "Index the repository again.", Careful, Refill},
		Paths: []string{"~/.cache/codebase-memory-mcp/*.stage.*"}, Env: "CBM_CACHE_DIR", MinDays: 1, Whole: true},
	{Info: Info{"Claude desktop VM", "The Linux virtual machine the Claude app uses to run tasks.", "The app has to download several GB again. State kept inside the VM may be lost.", "Quit Claude first. The app sets the VM up again when it needs it.", Careful, Download},
		Paths: []string{"~/Library/Application Support/Claude/vm_bundles"}},
	{Info: Info{"Claude Code conversations", "Transcripts of your sessions, for each project.", "You can no longer resume or search those sessions.", "Not possible.", Careful, Gone},
		Paths: []string{"~/.claude/projects/*"}, MinDays: 60, Whole: true},
	{Info: Info{"Claude Code job data", "Working files of one background job.", "Unmerged work or results that exist only in the job folder are lost.", "Not possible. Look inside first.", Careful, Gone},
		Paths: []string{"~/.claude/jobs/*"}, MinDays: 7, Whole: true},
	{Info: Info{"Codex sessions", "Transcripts of your Codex sessions.", "You can no longer resume those sessions.", "Not possible.", Careful, Gone},
		Paths: []string{"~/.codex/sessions"}, MinDays: 60},
	{Info: Info{"Codex runtimes", "Runtimes that Codex downloaded.", "Codex downloads them again.", auto, Rebuild, Download},
		Paths: []string{"~/.cache/codex-runtimes"}},

	// CI runners
	{Info: Info{"GitHub runner workspace", "Checkouts, tools and build output of a self-hosted runner.", "The next job checks out and installs from scratch. A running job fails.", "Stop the runner first. Created again by the next job.", Rebuild, Both},
		Paths: []string{"~/actions-runner*/_work"}},
	{Info: Info{"GitHub runner logs", "Diagnostic logs of a self-hosted runner.", "You lose the history for debugging the runner.", auto, Safe, Gone},
		Paths: []string{"~/actions-runner*/_diag"}},

	// Package managers and apps
	{Info: Info{"Homebrew downloads", "Installers and bottles Homebrew has downloaded. The command also removes old versions.", "Reinstalling a package downloads it again.", auto, Safe, Download},
		Paths: []string{"~/Library/Caches/Homebrew"}, Env: "HOMEBREW_CACHE", Cmd: []string{"brew", "cleanup", "-s", "--prune=all"}},
	{Info: Info{"mise cache", "Downloads and version lists used by mise.", "The next mise install downloads again. Installed tools stay.", auto, Safe, Download},
		Paths: []string{"~/AppData/Local/mise/cache", "~/Library/Caches/mise", "~/.cache/mise"}, Env: "MISE_CACHE_DIR"},
	{Info: Info{"iPhone and iPad backups", "Local device backups made with Finder.", "You cannot restore a device from them.", "Make a new backup. Check that iCloud has one first.", Careful, Gone},
		Paths: []string{"~/Library/Application Support/MobileSync/Backup/*"}, Whole: true},
	{Info: Info{"Old installer", "An installer or disk image in Downloads, untouched for a month.", "You would have to download it again.", "Download it again from its site.", Careful, Download},
		Paths: []string{"~/Downloads/*.dmg", "~/Downloads/*.pkg", "~/Downloads/*.iso", "~/Downloads/*.xip", "~/Downloads/*.deb", "~/Downloads/*.AppImage", "~/Downloads/*.exe", "~/Downloads/*.msi", "~/Downloads/*.msix"}, MinDays: 30, Whole: true},
	{Info: Info{"Old download", "An archive in Downloads, untouched for three months.", "You need its source to have it again.", "Look inside first. It is in the trash until you empty it.", Careful, Gone},
		Paths: []string{"~/Downloads/*.zip", "~/Downloads/*.rar", "~/Downloads/*.7z", "~/Downloads/*.gz", "~/Downloads/*.tgz", "~/Downloads/*.xz"}, MinDays: 90, Whole: true},
	{Info: Info{"Browser and app web cache", "Web pages, compiled scripts and graphics that a browser or an Electron app (VS Code, Slack, Discord, Claude) keeps to be faster.", "The next start is a little slower. Logins, settings and history stay.", "Quit the app first. " + auto, Safe, Refill},
		Paths: webCaches(), Match: isWebCache},
	{Info: Info{"App update leftovers", "Installers that apps downloaded to update themselves.", "Nothing, if the app is up to date. Otherwise it downloads the update again.", auto, Safe, Refill},
		Paths: []string{"~/Library/Caches/*.ShipIt", "~/Library/Caches/*/org.sparkle-project.Sparkle", "~/Library/Application Support/Google/GoogleUpdater/crx_cache", "~/Library/Application Support/Caches/*-updater", "~/AppData/Local/*-updater", "~/.cache/*-updater"}},
	{Info: Info{"Editor extension installers", "Copies of extension packages that VS Code has already installed.", "Nothing. Going back to an older extension version downloads it again.", auto, Safe, Refill},
		Paths: []string{"{appdata}/Code/CachedExtensionVSIXs", "{appdata}/Cursor/CachedExtensionVSIXs"}},
	{Info: Info{"Streaming cache", "Music and video that an app kept to avoid streaming it twice.", "It streams again. Offline downloads may have to be made again.", "Quit the app first. " + auto, Safe, Download},
		Paths: []string{"~/Library/Caches/com.spotify.client", "~/Library/Application Support/Spotify/PersistentCache", "~/.cache/spotify", "~/AppData/Local/Spotify/Storage", "~/AppData/Local/Spotify/Data"}},
	{Info: Info{"Compiler cache", "Compiled objects shared between builds (ccache, sccache, Bazel, Zig).", "The next build is slower, once.", auto, Safe, Build},
		Paths: []string{"~/.ccache", "~/.cache/ccache", "~/.cache/sccache", "~/.cache/bazel", "~/Library/Caches/bazel", "~/.cache/zig", "~/Library/Caches/ccache", "~/Library/Caches/Mozilla.sccache", "~/Library/Caches/zig", "~/AppData/Local/ccache", "~/AppData/Local/Mozilla/sccache", "~/AppData/Local/zig"}},
	{Info: Info{"Linter and editor index", "Results that linters, type checkers and IDEs saved to be faster.", "The next check or indexing is slower, once.", auto, Safe, Build},
		Paths: []string{"~/.cache/ruff", "~/.cache/mypy", "~/.cache/eslint", "~/.cache/prettier", "~/Library/Caches/typescript", "~/.cache/typescript"}},
	{Info: ideIndex, Paths: ideCaches()},
	{Info: Info{"Downloaded packages", "Packages that a developer tool downloaded and keeps for later installs.", "The next install downloads again. Installed programs keep working.", auto, Safe, Download},
		Paths: toolCaches()},
	{Info: Info{"NuGet packages", ".NET packages shared by all projects.", "The next dotnet restore downloads again.", "dotnet restore", Rebuild, Download},
		Paths: []string{"~/.nuget/packages"}, Env: "NUGET_PACKAGES"},
	{Info: Info{"Conda packages", "Downloaded and unpacked Conda packages. Environments link to them.", "Existing environments keep working. New ones download again.", auto, Rebuild, Download},
		Paths: []string{"~/miniconda3/pkgs", "~/anaconda3/pkgs", "~/miniforge3/pkgs", "~/mambaforge/pkgs"}, Cmd: []string{"conda", "clean", "--all", "--yes"}},
	{Info: Info{"Language version", "One version of a language installed by a version manager.", "Projects that ask for this version stop until you install it again.", "Install it again with the same tool (pyenv, rbenv, asdf, sdkman).", Careful, Download},
		Paths: []string{"~/.pyenv/versions/*", "~/.rbenv/versions/*", "~/.asdf/installs/*/*", "~/.sdkman/candidates/*/*"}, MinDays: 1, Whole: true},
	{Info: Info{"Haskell packages", "Compilers and libraries of Stack and Cabal.", "The next build downloads and compiles them again. This is slow.", "stack build, or cabal build", Rebuild, Both},
		Paths: []string{"~/.stack/snapshots", "~/.stack/programs", "~/.cabal/packages", "~/.cabal/store", "~/.local/state/cabal/store"}},
	{Info: Info{"Podman storage", "Images, containers and volumes of Podman.", "Every container, image and volume is lost.", "podman system df, then: podman system prune", Manual, Gone},
		Paths: []string{"~/.local/share/containers/storage", "~/.local/share/containers/podman"}},
	{Info: Info{"WSL disk", "The disk of a Linux system inside Windows.", "The whole Linux system and its files are lost.", "Clean up inside it, then: wsl --shutdown, and wsl --manage <name> --set-sparse true", Manual, Gone},
		Paths: []string{"~/AppData/Local/wsl", "~/AppData/Local/Packages/*/LocalState/ext4.vhdx"}},
	{Info: Info{"Game and graphics cache", "Compiled graphics shaders.", "Games and 3D apps stutter a little until it is filled again.", auto, Safe, Refill},
		Paths: []string{"~/AppData/Local/D3DSCache", "~/AppData/Local/NVIDIA/DXCache", "~/AppData/Local/NVIDIA/GLCache", "~/AppData/LocalLow/NVIDIA/PerDriverVersion/DXCache", "~/AppData/Local/AMD/DxCache", "~/.cache/mesa_shader_cache", "~/.cache/nvidia", "~/.steam/steam/steamapps/shadercache", "~/.local/share/Steam/steamapps/shadercache"}},
	{Info: Info{"Temporary files of your programs", "Files that programs put in your temp folder and often forget.", "Open programs keep the files they use. Finished ones do not need them.", auto, Safe, Refill},
		Paths: []string{"~/AppData/Local/Temp"}, Shared: true},
	{Info: Info{"Internet cache", "Web content cached by Windows for its apps.", "It loads again.", auto, Safe, Refill},
		Paths: []string{"~/AppData/Local/Microsoft/Windows/INetCache", "~/AppData/Local/Mozilla/Firefox/Profiles/*/cache2"}},
	{Info: Info{"Sandboxed app cache", "Cache of an app that runs in a sandbox.", "The app loads or computes it again.", "Quit the app first. " + auto, Safe, Refill},
		Paths: []string{"~/Library/Containers/*/Data/Library/Caches", "~/.var/app/*/cache", "~/snap/*/common/.cache"}, General: true},
	{Info: Info{"App cache", "Files an app keeps to be faster.", "The app downloads or computes them again. Offline media may need a new download.", "Quit the app first. " + auto, Safe, Refill},
		Paths: []string{"~/Library/Caches/*", "~/.cache/*"}, General: true},
	{Info: Info{"App logs", "Log files written by apps.", "You lose the history for debugging problems.", auto, Safe, Gone},
		Paths: []string{"~/Library/Logs", "~/AppData/Local/CrashDumps", "~/AppData/Local/Microsoft/Windows/WER", "~/.local/state/log"}, Shared: true},

	// System
	{Info: Info{"Package downloads (apt, dnf, pacman)", "Packages the system has installed already.", "Reinstalling downloads them again.", "Clean with: sudo apt clean, sudo dnf clean all or sudo pacman -Sc", Manual, Download},
		Paths: []string{"/var/cache/apt", "/var/cache/dnf", "/var/cache/libdnf5", "/var/cache/pacman/pkg"}},
	{Info: Info{"System journal", "Logs of the Linux system.", "You lose old system logs.", "sudo journalctl --vacuum-size=200M", Manual, Gone},
		Paths: []string{"/var/log/journal"}},
	{Info: Info{"Windows update downloads", "Updates that Windows has downloaded.", "Windows downloads a pending update again.", "Settings > System > Storage > Temporary files, or run: cleanmgr", Manual, Download},
		Paths: []string{"{sys}/Windows/SoftwareDistribution/Download"}},
	{Info: Info{"Previous Windows", "The Windows version from before the last big update.", "You can no longer go back to that version.", "Settings > System > Storage > Temporary files > Previous Windows installation", Manual, Gone},
		Paths: []string{"{sys}/Windows.old"}},
	{Info: Info{"Windows component store", "Copies of system files for updates and repairs. The size shown is too high, because files are shared with Windows itself.", "Windows cannot update or repair itself.", "In an administrator terminal: Dism /Online /Cleanup-Image /StartComponentCleanup", Manual, Gone},
		Paths: []string{"{sys}/Windows/WinSxS"}},
	{Info: Info{"Windows temp folder", "Temporary files of system services.", "A running installer may fail.", "Settings > System > Storage > Temporary files", Manual, Refill},
		Paths: []string{"{sys}/Windows/Temp"}},
	{Info: Info{"Hibernation file", "Memory saved to disk for hibernation and fast startup.", "The computer can no longer hibernate.", "In an administrator terminal: powercfg /h off", Manual, Refill},
		Paths: []string{"{sys}/hiberfil.sys"}},
	{Info: Info{"Snap packages", "Installed snaps, with older versions of each.", "Those apps stop working.", "List old versions: snap list --all. Keep fewer: sudo snap set system refresh.retain=2", Manual, Download},
		Paths: []string{"/var/lib/snapd/snaps"}},
	{Info: Info{"Flatpak apps", "Installed Flatpak apps and runtimes.", "Those apps stop working.", "Remove what no app uses: flatpak uninstall --unused", Manual, Download},
		Paths: []string{"/var/lib/flatpak", "~/.local/share/flatpak"}},
	{Info: Info{"System diagnostics", "Logs that macOS keeps for diagnosis.", "Support cannot look at past problems.", "macOS limits their size by itself. To clear: sudo log erase --all", Manual, Gone},
		Paths: []string{"/private/var/db/diagnostics"}},
	{Info: Info{"Crash dumps", "Memory images of programs that crashed.", "You cannot debug those crashes.", auto, Safe, Gone},
		Paths: []string{"/cores", "/var/lib/systemd/coredump"}},
}

var ideIndex = Info{"IDE index", "Indexes and caches of a JetBrains IDE or Android Studio. Local History is not part of it.", "Opening a project takes longer, once.", "Quit the IDE first. " + auto, Safe, Build}

func ideCaches() (out []string) {
	for _, base := range []string{"~/Library/Caches/", "~/.cache/", "~/AppData/Local/"} {
		for _, ide := range []string{"JetBrains/*/", "Google/AndroidStudio*/"} {
			out = append(out, base+ide+"caches", base+ide+"index")
		}
	}
	return out
}

// chromiumCaches are the folder names that Chromium, and so every Electron
// app, uses for data it can make again.
var chromiumCaches = []string{"Cache", "Code Cache", "CachedData", "GPUCache", "GPUPersistentCache", "DawnCache", "DawnGraphiteCache",
	"DawnWebGPUCache", "GrShaderCache", "GraphiteDawnCache", "ShaderCache", "component_crx_cache", "extensions_crx_cache"}

func webCaches() (out []string) {
	for _, name := range chromiumCaches {
		for _, base := range []string{
			"{appdata}/*/", "{appdata}/*/Partitions/*/", "{appdata}/*/User Data/*/", "{appdata}/*/*/", "{appdata}/*/*/*/",
			"~/AppData/Local/*/", "~/AppData/Local/*/User Data/*/", "~/AppData/Local/*/*/User Data/", "~/AppData/Local/*/*/User Data/*/",
		} {
			out = append(out, base+name)
		}
	}
	return append(out, "~/Library/Caches/Google/Chrome")
}

// isWebCache checks the only name that others use too.
func isWebCache(n *scan.Node) bool { return n.Name != "Cache" || n.Child("Cache_Data") != nil }

func playwright() (out []string) {
	for _, base := range []string{"~/Library/Caches/", "~/.cache/", "~/AppData/Local/"} {
		for _, browser := range []string{"chromium", "firefox", "webkit", "ffmpeg"} {
			out = append(out, base+"ms-playwright/"+browser+"*")
		}
	}
	return out
}

func toolCaches() (out []string) {
	for _, name := range []string{"colima", "aube", "deno", "electron", "Coursier", "coursier", "composer", "Cypress", "node", "pypoetry/artifacts", "pypoetry/cache", "torch", "whisper", "pre-commit",
		"pdm", "helm", "terraform", "trivy", "flutter", "swift-package-manager", "gopls", "vcpkg", "lima", "buf", "hatch", "goreleaser", "gem", "bazelisk"} {
		out = append(out, "~/Library/Caches/"+name, "~/.cache/"+name, "~/AppData/Local/"+name+"/Cache")
	}
	return append(out, "~/.terraform.d/plugin-cache", "~/.ivy2/cache", "~/.sbt/boot", "~/.konan", "~/.hex/packages", "~/.gem/ruby/*/cache",
		"~/.bundle/cache", "~/.pyenv/cache", "~/.rbenv/cache", "~/.sdkman/archives", "~/.composer/cache", "~/.expo/*-cache", "~/.expo/expo-go", "~/.android/cache",
		"~/.docker/buildx/cache", "~/AppData/Local/NuGet/v3-cache", "~/AppData/Local/Composer", "~/AppData/Local/vcpkg/archives",
		"~/scoop/cache", "~/Library/Arduino15/staging", "~/.arduino15/staging")
}

// places explains things that are not offered for cleaning.
var places = []Rule{
	{Info: Info{"Your home folder", "Everything that belongs to your account.", "You would lose all of it.", "Only from a backup.", Keep, Gone}, Paths: []string{"~"}},
	{Info: Info{"macOS system files", "The sealed operating system. macOS blocks changes here.", "The computer would not start.", "Reinstall macOS.", Keep, Download}, Paths: []string{"/System"}},
	{Info: Info{"Swap and sleep image", "Memory that the system moved to disk.", "It is in use now. Restarting the computer shrinks it.", "Restart.", Keep, Refill}, Paths: []string{"/private/var/vm"}},
	{Info: Info{"Shared temp folder", "Files that programs put in /tmp.", "Running programs may fail.", "Restarting may clean part of it.", Careful, Gone}, Paths: []string{"/private/tmp", "/tmp"}},
	{Info: Info{"Temporary files", "Temporary files and caches of apps and the system.", "Running apps may fail.", "Restarting cleans part of it. Do not delete by hand.", Keep, Gone}, Paths: []string{"/private/var/folders"}},
	{Info: Info{"System databases", "Internal databases of the operating system.", "Parts of the system break.", "None.", Keep, Gone}, Paths: []string{"/private/var/db"}},
	{Info: Info{"Unix system files", "Programs and libraries of the operating system.", "The computer would not work.", "Reinstall the system.", Keep, Download}, Paths: []string{"/usr", "/bin", "/sbin", "/lib", "/etc", "/private/etc", "/boot"}},
	{Info: Info{"Homebrew", "Programs you installed with Homebrew.", "Those programs disappear, and so do projects that link to them.", "brew list, then: brew uninstall <name>", Keep, Download}, Paths: []string{"/opt/homebrew", "/usr/local/Homebrew", "/home/linuxbrew"}},
	{Info: Info{"Flutter SDK", "The Flutter toolkit and its engine downloads.", "You cannot build Flutter apps.", "Install Flutter again.", Rebuild, Download}, Paths: []string{"/opt/homebrew/share/flutter"}},
	{Info: Info{"Command Line Tools", "Apple's compiler, git and headers.", "git, clang and Homebrew builds stop working.", "xcode-select --install", Keep, Download}, Paths: []string{"/Library/Developer/CommandLineTools"}},
	{Info: Info{"Applications", "Installed apps.", "The app is removed. Its documents and settings usually stay in your Library.", "Install it again.", Careful, Download}, Paths: []string{"/Applications", "~/Applications"}},
	{Info: Info{"Xcode", "Apple's development environment.", "You cannot build iOS or macOS apps.", "App Store.", Careful, Download}, Paths: []string{"/Applications/Xcode*.app"}},
	{Info: Info{"SSH keys", "Your keys for servers and Git hosts.", "You lose access until you create and register new keys.", "Not possible.", Keep, Gone}, Paths: []string{"~/.ssh"}},
	{Info: Info{"GPG keys", "Your keys for signing and encryption.", "Data encrypted with them cannot be read again.", "Not possible.", Keep, Gone}, Paths: []string{"~/.gnupg"}},
	{Info: Info{"Keychains", "Your saved passwords and certificates.", "You lose them.", "Not possible.", Keep, Gone}, Paths: []string{"~/Library/Keychains", "/Library/Keychains"}},
	{Info: Info{"App data", "Settings, databases and logins of your apps.", "The app starts as new. Data that is not synced is lost.", "Only from a backup.", Careful, Gone}, Paths: []string{"~/Library/Application Support", "~/Library/Containers", "~/Library/Group Containers", "/Library/Application Support"}},
	{Info: Info{"iCloud Drive", "Local copies of your iCloud files.", "Deleting here also deletes on iCloud and your other devices.", "In Finder choose Remove Download to free space only.", Keep, Gone}, Paths: []string{"~/Library/Mobile Documents"}},
	{Info: Info{"Mail", "Your downloaded mail.", "IMAP mail downloads again. Mail stored only here is lost.", "Remove attachments in the Mail app.", Careful, Gone}, Paths: []string{"~/Library/Mail"}},
	{Info: Info{"mise tools", "Tools and languages installed by mise.", "Those tools stop working until you run mise install.", "Remove unused versions: mise prune", Rebuild, Download}, Paths: []string{"~/.local/share/mise"}},
	{Info: Info{"Codebase index", "Search indexes of your repositories for codebase-memory.", "Repositories must be indexed again.", "Index the repository again.", Rebuild, Build}, Paths: []string{"~/.cache/codebase-memory-mcp"}},
	{Info: Info{"Configuration", "Settings of command line tools, sometimes with logins.", "Tools go back to defaults and you log in again.", "From your dotfiles repository, if they are in it.", Careful, Gone}, Paths: []string{"~/.config"}},
	{Info: Info{"Claude Code data", "Settings, plugins, sessions and memory of Claude Code.", "You lose settings and session history.", "Not possible.", Careful, Gone}, Paths: []string{"~/.claude"}},
	{Info: Info{"Codex data", "Settings, login and sessions of Codex.", "You log in again and lose session history.", "Not possible.", Careful, Gone}, Paths: []string{"~/.codex"}},
	{Info: Info{"VS Code extensions", "Installed editor extensions.", "The extensions are missing until you reinstall them.", "Settings Sync, or install again.", Rebuild, Download}, Paths: []string{"~/.vscode"}},
	{Info: Info{"Personal files", "Your own documents and media.", "Lost, unless you have a backup or sync them.", "Only from a backup.", Careful, Gone}, Paths: []string{"~/Documents", "~/Desktop", "~/Pictures", "~/Movies", "~/Music", "~/Downloads"}},
	{Info: Info{"Windows", "The operating system.", "The computer would not start.", "Reinstall Windows.", Keep, Download}, Paths: []string{"{sys}/Windows"}},
	{Info: Info{"Programs", "Installed programs.", "The program stops working.", "Uninstall it in Settings > Apps, never by deleting the folder.", Keep, Download}, Paths: []string{"{sys}/Program Files", "{sys}/Program Files (x86)"}},
	{Info: Info{"Shared program data", "Data and installers that programs share between users.", "Programs may fail, or may not uninstall.", "Uninstall programs in Settings > Apps.", Keep, Gone}, Paths: []string{"{sys}/ProgramData"}},
	{Info: Info{"Page file", "Memory that Windows moved to disk.", "It is in use now.", "Windows manages its size.", Keep, Refill}, Paths: []string{"{sys}/pagefile.sys", "{sys}/swapfile.sys"}},
	{Info: Info{"App data", "Settings, databases and logins of your apps.", "The app starts as new. Data that is not synced is lost.", "Only from a backup.", Careful, Gone}, Paths: []string{"~/AppData/Local", "~/AppData/Roaming", "~/AppData/LocalLow"}},
	{Info: Info{"OneDrive", "Local copies of your OneDrive files.", "Deleting here also deletes in the cloud and on your other devices.", "Right-click, then Free up space.", Keep, Gone}, Paths: []string{"~/OneDrive"}},
	{Info: Info{"IDE data", "Caches of an IDE, together with its Local History: earlier versions of files you edited.", "Edits that you did not commit may be lost.", "Not possible. diskwise offers the parts that are only cache.", Careful, Gone}, Paths: []string{"~/Library/Caches/JetBrains", "~/.cache/JetBrains", "~/Library/Caches/Google", "~/.cache/Google"}},
	{Info: Info{"Hugging Face data", "Downloaded models, and your login.", "You log in again and download again.", "huggingface-cli login", Careful, Download}, Paths: []string{"~/.cache/huggingface"}},
	{Info: Info{"rclone cache", "Cache of rclone. Files that wait for their upload are here too.", "Changes that were not uploaded yet are lost.", "Not possible.", Careful, Gone}, Paths: []string{"~/.cache/rclone", "~/Library/Caches/rclone"}},
	{Info: Info{"Playwright data", "Browsers for tests, and profiles of automated browsers.", "Tests need the browsers again, and automated browsers their logins.", "npx playwright install", Careful, Download}, Paths: []string{"~/.cache/ms-playwright", "~/Library/Caches/ms-playwright"}},
	{Info: Info{"Poetry data", "Package cache, and the Python environments of Poetry projects.", "Those projects do not run until you install again.", "poetry install", Careful, Download}, Paths: []string{"~/.cache/pypoetry", "~/Library/Caches/pypoetry"}},
	{Info: Info{"Database backup or dump", "A copy of a database.", "You lose that copy.", "Only from another backup.", Careful, Gone}, Paths: []string{"~/*.sql", "~/*.dump"}},
}

// names explains folders that mean the same thing anywhere.
var names = map[string]Info{
	".git": {"Git history", "All commits, branches and stashes of this repository.", "Unpushed commits, local branches and stashes are lost.", "git clone brings back only what was pushed. To shrink it: git gc", Keep, Gone},
}

type artifact struct {
	Info
	name    string
	markers []string // globs next to the folder; one must exist
	venv    bool     // must hold pyvenv.cfg; matches any name
	all     bool     // every marker must exist, not only one
	generic bool     // common name: also require that git ignores it
}

var pythonEnv = Info{"Python environment", "A virtual environment with a project's packages.", "The project does not run until you create it again. Packages you added by hand are lost.", "uv sync, or: python -m venv and pip install -r requirements.txt", Rebuild, Download}

func built(name, title, what, back string, markers ...string) artifact {
	return artifact{Info: Info{title, what, "The next build or check is slower, once.", back, Rebuild, Build}, name: name, markers: markers}
}

// builtAny is built for several folder names that mean the same.
func builtAny(names []string, title, what, back string, markers ...string) (out []artifact) {
	for _, n := range names {
		out = append(out, built(n, title, what, back, markers...))
	}
	return out
}

func common(a artifact) artifact { a.generic = true; return a }

var testEnvs = Info{"Test environments", "Python environments made by tox or nox.", "The next run creates them again.", "tox, or nox", Rebuild, Download}

var artifacts = slices.Concat(
	builtAny([]string{".angular"}, "Angular cache", "Build cache of the Angular command line.", "ng build", "angular.json", "package.json"),
	builtAny([]string{".nuxt", ".svelte-kit", ".output", ".astro", ".docusaurus"}, "Web framework build", "Build output of a web framework.", "Run the project's build.", "package.json"),
	builtAny([]string{".parcel-cache", ".vite", ".metro", ".expo"}, "Bundler cache", "Saved results of a JavaScript bundler.", auto, "package.json"),
	builtAny([]string{".mypy_cache", ".pytest_cache", ".ruff_cache"}, "Python tool cache", "Saved results of Python checkers and tests.", auto),
	builtAny([]string{"__pycache__"}, "Python tool cache", "Compiled Python files.", auto),
	builtAny([]string{".stack-work"}, "Haskell build output", "Compiled Haskell code.", "stack build", "stack.yaml", "package.yaml", "*.cabal"),
	builtAny([]string{"dist-newstyle"}, "Haskell build output", "Compiled Haskell code.", "cabal build", "cabal.project", "*.cabal"),
	builtAny([]string{"_build"}, "Elixir build output", "Compiled Elixir code.", "mix compile", "mix.exs"),
	builtAny([]string{"zig-cache", ".zig-cache", "zig-out"}, "Zig build output", "Compiled Zig code.", "zig build", "build.zig"),
	builtAny([]string{".godot"}, "Godot cache", "Imported assets of a Godot project.", "Open the project in Godot.", "project.godot"),
	builtAny([]string{"cmake-build-*"}, "CMake build output", "Compiled C and C++ code.", "Build the project again.", "CMakeLists.txt"),
	builtAny([]string{"cdk.out"}, "Build output", "Files made by this project's build.", "cdk synth", "cdk.json"),
	builtAny([]string{"DerivedDataCache"}, "Unreal build output", "Converted assets of an Unreal project.", "Open the project in Unreal.", "*.uproject"),
	builtAny([]string{"Intermediate"}, "Unreal build output", "Build files of an Unreal project.", "Build the project again.", "*.uproject"),
	[]artifact{
		common(built("obj", ".NET build output", "Compiled .NET code.", "dotnet build", "*.csproj", "*.fsproj", "*.vbproj")),
		common(built("bin", ".NET build output", "Compiled .NET code.", "dotnet build", "*.csproj", "*.fsproj", "*.vbproj")),
		common(built("coverage", "Test reports", "Coverage reports of a test run.", "Run the tests again.", "package.json", "go.mod", "pyproject.toml")),
		common(built("out", "Build output", "Files made by this project's build.", "Run the project's build.", "package.json", "build.gradle*", "CMakeLists.txt")),
		{Info: Info{"Unity library", "Imported assets and compiled code of a Unity project.", "Opening the project takes long, once.", "Open the project in Unity.", Rebuild, Build}, name: "Library", markers: []string{"Assets", "ProjectSettings"}, all: true},
		{Info: Info{"PHP dependencies", "Packages this project needs (vendor).", "The project does not run until you install again.", "composer install", Rebuild, Download}, name: "vendor", markers: []string{"composer.json"}, generic: true},
		{Info: Info{"Elixir dependencies", "Packages this project needs (deps).", "The project does not build until you fetch them again.", "mix deps.get", Rebuild, Download}, name: "deps", markers: []string{"mix.exs"}, generic: true},
		{Info: Info{"Pixi environment", "Packages of a Pixi project.", "The project does not run until you install again.", "pixi install", Rebuild, Download}, name: ".pixi", markers: []string{"pixi.toml", "pyproject.toml"}},
		{Info: Info{"Node dependencies", "Packages this project needs (node_modules).", "The project does not run until you install again.", "npm install, pnpm install or yarn", Rebuild, Download}, name: "node_modules", markers: []string{"package.json"}},
		{Info: Info{"Rust build output", "Compiled Rust code (target).", "The next cargo build starts from zero.", "cargo build", Rebuild, Build}, name: "target", markers: []string{"Cargo.toml"}},
		{Info: Info{"Maven build output", "Compiled Java code (target).", "The next build starts from zero.", "mvn package", Rebuild, Build}, name: "target", markers: []string{"pom.xml"}},
		{Info: pythonEnv, venv: true},
		{Info: Info{"Next.js build", "Build output and cache of Next.js.", "The next build is slower, once.", "next build", Safe, Build}, name: ".next", markers: []string{"package.json"}},
		{Info: Info{"Turborepo cache", "Saved task results.", "The next build is slower, once.", auto, Safe, Build}, name: ".turbo", markers: []string{"package.json"}},
		{Info: Info{"Gradle project cache", "Gradle's cache for this project.", "The next build is slower, once.", auto, Safe, Build}, name: ".gradle", markers: []string{"build.gradle*", "settings.gradle*", "gradlew"}},
		{Info: Info{"CocoaPods dependencies", "iOS libraries of this project.", "Xcode cannot build it until you install again.", "pod install", Rebuild, Download}, name: "Pods", markers: []string{"Podfile"}},
		{Info: Info{"Dart tool cache", "Generated files of a Dart or Flutter project.", "Run flutter pub get before the next build.", "flutter pub get", Rebuild, Build}, name: ".dart_tool", markers: []string{"pubspec.yaml"}},
		{Info: Info{"Terraform providers", "Downloaded provider plugins and modules.", "Run terraform init again.", "terraform init", Rebuild, Download}, name: ".terraform", markers: []string{"*.tf"}},
		{Info: Info{"Xcode build output", "Build output and indexes of a project.", "The next build is slower, once.", auto, Safe, Build}, name: "DerivedData"},
		{Info: Info{"Swift build output", "Compiled Swift package code.", "The next build starts from zero.", "swift build", Rebuild, Both}, name: ".build", markers: []string{"Package.swift"}},
		{Info: Info{"Build output", "Files made by this project's build.", "The next build creates them again. Signed or release files kept only here are lost.", "Run the project's build.", Rebuild, Build}, name: "build", markers: []string{"build.gradle*", "pubspec.yaml", "package.json", "*.xcodeproj", "CMakeLists.txt", "pyproject.toml"}, generic: true},
		{Info: Info{"Build output", "Files made by this project's build.", "The next build creates them again. Signed or release files kept only here are lost.", "Run the project's build.", Rebuild, Build}, name: "dist", markers: []string{"package.json", ".goreleaser.y*ml", "pyproject.toml"}, generic: true},
		{Info: testEnvs, name: ".tox"},
		{Info: testEnvs, name: ".nox"},
	},
)
