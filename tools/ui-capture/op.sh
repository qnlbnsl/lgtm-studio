#!/bin/sh
# Run the pinned OpenPencil CLI inside a throwaway container named uicap-op.
exec docker exec -i uicap-op bun /src/packages/cli/dist/index.mjs "$@"
