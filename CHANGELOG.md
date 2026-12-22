## v0.1.5 (2026-12-22)

This release adds support for upstream `frps` SSH gateway flags (`clientID` and proxy `metadatas`), introduces optional SSH server host key verification, fixes cross-compilation and Windows packaging bugs, and upgrades the Go toolchain to 1.27.0.

### Features & Improvements
- **Upstream SSH Gateway Flags**: Added support for `clientID` (`--client-id`, single-proxy configs only to avoid duplicate online client conflicts on `frps`) and proxy-level `metadatas` (`--metadatas k1=v1,k2=v2`) with strict input validation.
- **SSH Host Key Verification**: Added optional server host key checks via `-ssh-host-key-fingerprint` (standalone `tiny-frpc`) and `-ssh-known-hosts` (both `tiny-frpc` and `tiny-frpc-ssh`).
- **Build & Packaging Fixes**: Fixed `Makefile.cross-compiles` so `GOARM=6` and `GOMIPS=softfloat` (`mips` / `mipsle`) are properly passed to `go build` with fail-fast error handling, and fixed the Windows standalone binary name in `package.sh` (`frpc.exe` -> `tiny-frpc.exe`).
- **Testing, CI & Documentation**: Added in-memory (zero-socket) SSH lifecycle and host key verification tests, restored CI binary size checks (`make check-size`), upgraded Go to 1.27.0, and documented `systemd` / OpenWrt `procd` service templates.

## v0.1.4 (2026-12-20)

This release significantly improves tunnel reliability, graceful shutdown, and configuration safety for both standalone (`tiny-frpc`) and native SSH (`tiny-frpc-ssh`) builds, and upgrades the Go toolchain to 1.24.

### Features & Improvements
- **Automatic Reconnect & Keepalive**: Added exponential backoff reconnects, SSH keepalive watchdogs, and remote session exit detection for both standalone and native SSH runners.
- **Ephemeral SSH Key Fallback**: Standalone mode now prefers `~/.ssh/{id_rsa,id_ed25519,id_ecdsa}` and automatically falls back to an in-memory ephemeral `ed25519` key when no local key is available, allowing zero-config startup on embedded devices and read-only filesystems.
- **Graceful Shutdown & Exit Codes**: Coordinated cancellation across tunnels and subprocesses, fixed `Start`/`Close` races and connection leaks, restored default signal handling on second `SIGINT`/`SIGTERM`, and return non-zero exit codes on startup/config errors.
- **Configuration & Security Hardening**: Switched template rendering from `html/template` to `text/template`, replaced config panics with proper errors, added port/auth/visitor validation, validated full JSON fallback buffers, passed native SSH arguments safely as slices, and redacted sensitive credentials (`token`, `httpPassword`, `secretKey`) from logs.
- **Toolchain & Dependencies**: Upgraded Go to 1.24 and updated dependencies and release workflows.

## v0.1.3 (2024-06-08)

This release focuses on enhancing code readability, ensuring compliance with Golang standards, and upgrading our CI/CD infrastructure. We’ve also improved error handling mechanisms and updated dependencies to maintain security and performance.

### Improvements
- **Code Readability**: Refactored code to enhance readability and maintainability.
- **Golang Standards Compliance**: Updated code to fully comply with Golang coding standards and best practices.
- **CI/CD Enhancements**: Improved CI/CD pipelines to ensure more reliable builds and deployments.
- **Error Handling**: Improved error handling mechanisms throughout the codebase.
- **Dependencies**: Updated dependencies to the latest versions for better security and performance.

## v0.1.2 (2024-04-15)

This release introduces a set of code optimizations, improvements to documentation, and an extension of the testing suite. This is a patch release and does not contain any breaking changes or new features. It is backwards compatible with v0.1.1.

### Improvements

**Code Optimization**: Refactored some parts of the codebase to enhance performance and readability.

**Documentation**: Updated and added inline documentation and comments to make the codebase more accessible for new contributors.

**Unit Testing**: Increased test coverage by adding new unit tests for previously untested functions.


## v0.1.1 (2024-04-12)
Init Project.

## v0.1.0 (2024-04-11)
Init Project.