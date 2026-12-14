//go:build relay_container

package dashboard

// Docker forwards published ports to the container's bridge interface.
// Only the Compose image uses this tag. Its host ports bind to IPv4 loopback.
const persistentBind = "0.0.0.0:"
