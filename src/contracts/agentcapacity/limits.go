// Package agentcapacity defines the limits of the complete AgentStarts snapshot.
package agentcapacity

// Max bounds the number of agents a machine can report in one inventory, even
// after a restart or when the owner has lowered the limit for new starts.
const Max = 8192

// Each entry needs at most 284 bytes for three identifiers, both flags,
// sixteen ten-byte request numbers and their tags and lengths. Reserve room
// for the event headers and the enclosing OpenRequest.
const (
	InventoryEventBytes = 2304 << 10
	InventoryFrameBytes = InventoryEventBytes + 16
)
