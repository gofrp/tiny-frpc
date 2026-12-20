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