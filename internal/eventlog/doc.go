// Package eventlog is the synced half of the app's persistence (ADR 0004).
//
// Every state change is an Event appended to a per-device, append-only JSONL
// log inside the Library:
//
//	<library>/.alexandria/library.json                    stable Library id
//	<library>/.alexandria/events/<device-id>/<YYYY-MM>.jsonl
//
// A device only ever writes into its own directory, so two devices never write
// the same file and a sync tool (Drive, git, a copy) never has to merge one.
// Reading merges every device's log into one deterministic total order.
//
// The device id is per machine and lives outside the Library, in the user's
// config directory, so it is never synced.
package eventlog
