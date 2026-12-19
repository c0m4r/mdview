// Defining this symbol opts the mdview executable into the sandbox that
// pkg/sandbox sets up from an ELF constructor, before the Go runtime starts.
// Test binaries do not define it and therefore run unsandboxed.
int mdview_sandbox_enabled = 1;
