// Package core is the OS-free part of the service that both clients
// assemble (#185, docs/design/linux-agent.md §3): the command engine (one
// dispatch path for every caller, the grace rule, last_command), the
// schedule slot's hooks, view and persistence, state.json, the
// notification bus with its live Telegram sink, the release check and
// power.started.
//
// It never imports the root service or anything Windows-only. Each client
// fills the func fields with its own catalogue, configuration and log, and
// keeps the OS glue (what a command actually does) to itself: the Windows
// client in the root service package, the Linux client in cmd/linux.
package core
