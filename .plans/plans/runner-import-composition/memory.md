# What one imported screen costs on a laptop

On 2027-01-01 the owner chose a laptop with 16 gigabytes of memory as the reference machine. A request for one screen should build that screen and its dependencies. A whole canvas is too large a unit of work.

## What the read experiment showed

**Confirmed live in an isolated editor image built from the merged drawing change.** For the selected Studio screen, 331 other screen frames shared the canvas. Building that canvas used 147,094 graph nodes. Selecting the screen and the definitions it uses built 601 nodes. Both paths returned the same screen identifier, snapshot, proof and sampled properties of all 408 layers in the expanded screen.

Peak memory is the process high-water mark in mebibytes (MiB), rounded to the nearest MiB. The time starts after the compressed bytes arrive. It includes indexing, graph construction and verification. Each row is one cold run. The two paths below the canvas row are experiments.

| Drawing | What the reader built | Graph nodes | Peak memory | Time |
|---|---|---:|---:|---:|
| Studio | Canvas and dependencies | 147,094 | 3,516 MiB | 33.67 seconds |
| Studio | One screen with the existing indexes | 601 | 1,132 MiB | 8.36 seconds |
| Studio | One screen with a compact index | 601 | 377 MiB | 2.59 seconds |
| The sample repository | Canvas and dependencies | 9,452 | 567 MiB | 3.87 seconds |
| The sample repository | One screen with the existing indexes | 273 | 331 MiB | 1.97 seconds |
| The sample repository | One screen with a compact index | 273 | 189 MiB | 1.31 seconds |

The second run of the compact reader also finished on both copies under a hard 512 MiB limit without swap. That limit applied to the selected read only. Screen selection ran separately. These are Linux container measurements. They exclude browser capture, rendering, saving, other workers and the operating system. No physical laptop test has run.

**By reading the merged sources.** The path in `deploy/openpencil-tools/ui-pages.mjs:9–55` opens an OpenPencil reader, scans a second record index, and populates whole canvases when a layer is requested. The reader without populated canvases still retains document metadata. In an instrumented Studio run its process held 728 MiB after collection. Adding the second index raised that to 1,022 MiB. The compressed Studio drawing is 6,751,871 bytes. Its inflated message occupies 111,942,452 bytes. The rest of the measured cost includes decoded records, lookup tables, expanded instance layers, temporary objects and runtime memory.

The [read probe](read-probe.mjs) indexes record ranges and relationships in typed arrays. It passes 421 of 315,428 records to the Studio screen reader. It retains the original resource payloads and builds a temporary archive in memory. It still scans the complete encoded message once. It handles direct component references in the two selected examples. Both selected screens lacked outgoing links. Definitions with slots, swaps, styles, layout dependencies, video, complex interactions and incomplete references require broader coverage. A successful comparison on two screens does not establish general compatibility.

## What a partial save can get wrong

**Confirmed live in the packaged editor with the [synthetic write probe](write-probe.mjs).** An icon nested in a button appears on three screens. Changing its width from 20 to 15 reached all three when the experiment included every user. The local opacity override of 35 percent survived. Deliberately omitting two users during a selective save left their widths at 20. All three screen snapshots and existing proofs still matched the fully updated reference.

A second experiment appended a frame after five siblings. When the experiment loaded just the first sibling, the new frame appeared third. Two children shared an ordering key. Both the full and incomplete writes changed one record. Counting records alone missed the error. These failures were induced in isolated experiments. The installed editor normally loads more data.

**Confirmed on private copies by the investigator using a local OpenPencil build.** A style edit in the sample repository changed a master and its 52 users. The selective output matched the full reference byte for byte. Omitting all its users left 52 stale instances. On Studio, the investigator changed one master’s opacity and updated 193 instances. That produced 194 changed records and 1,224 graph nodes with zero populated canvases. Reopening confirmed the 193 inherited values. Peak memory was 2.43 gibibytes for the write and 2.28 gibibytes for the separate verification. Both processes still retained the existing indexes. This edit took 11.62 seconds to save and 9.76 seconds to verify. It cannot be directly compared with the reported 129 to 142 seconds for a structural redraw.

## How the implementation should bound the work

1. Build one index per file digest. Keep byte ranges, parent and sibling order, forward references, reverse uses and the highest allocated identifiers. Spill large tables and decompressed blocks to private temporary storage when needed. Limit decompression, assets and decoded fields before allocation. Discard the index on an external edit.
2. Resolve the requested roots, enclosing layout requirements, linked destinations, definitions, nested instances, replacements, slots, variables, styles and assets. Track visited records and validate missing references. Keep sibling headers for ordering. Load sibling contents only when a layout or effect requires them. Include the same dependencies in the isolated check process.
3. For a shared edit, compute affected occurrences from the before and proposed after states. Walk nested definitions to their outermost users. Update inherited fields in bounded groups and preserve explicit differences. Accumulate record changes against a single immutable input and reserve identifiers and order once. Never publish an intermediate group.
4. Stream untouched bytes and resources through to a new candidate. Reopen it in a fresh process. Recompute effective geometry, text, paints, bindings, target paths, ordering and explicit overrides independently of the writer. Include derived instance fields in future proofs. Compare against expected occurrences and changed records. Verify unrelated records and resource identities. Publish only after the runner rechecks the base digest and write authority.
5. Enforce one aggregate allowance across all import drawing processes on a machine. Include children, retained indexes, staged outputs and overlapping verification in the accounting. Shrink batches or evict idle graphs before admitting work. Use the lower of host availability and any process group limit. Queue an independent job before it would overcommit the budget. Keep the five-minute job limit. If a necessary operation cannot fit, return a resumable reason and leave the drawing untouched. Never retry by loading everything.
6. Test on a 16 gigabyte laptop with two drawings, a browser preview and concurrent review. The proposed initial targets are 512 MiB for a single cold read of these fixtures and 2 gibibytes combined for import drawing processes. The latter remains unproven. Measure process group peak, swap, queue delay, time, bytes read, root counts, component propagation and any unrelated expansion. Repeat after 100 alternating screens. Verify the same result after eviction, cancellation and restart. Measure a dense shared structural edit separately.

**Source anchors.** In the pinned OpenPencil tree, `packages/fig/src/document/read.ts:460–498` and `dependency-closure.ts:120–190` select descendants and dependencies. The experiment uses `loadReaderVariants` from `packages/core/src/kiwi/fig/session/document-state.ts:248` on a screen. That use is outside its documented variant purpose. In `packages/core/src/io/formats/fig/export/patch/index.ts:194–213,294–319,541–553`, sibling positions and the exporter's component page loads must both be addressed. In Studio, `deploy/openpencil-tools/ui-spec.mjs:320–363,896–921` omits expanded instance children from the usual layer hash while following the referenced masters. Preserve the existing full-file reference tests on small generated fixtures.

## How to repeat the investigation

Use a private copy of a trusted snapshot. Run from this directory with the locally installed editor image and paths to the two disposable copies. The [launcher](run-probe.sh) selects the median stored frame with instances on the busiest screen canvas before the timed runs. Each run has two processors, four gibibytes of memory, no swap, no network and no mounted directories. The optional third argument changes only the compact path's memory ceiling. The command exits on a mismatch. Keep the drawings and private identifiers outside version control.

```sh
sh run-probe.sh "$EDITOR_IMAGE" "$LARGE_COPY" 512m
sh run-probe.sh "$EDITOR_IMAGE" "$SMALL_COPY" 512m
docker run --rm --pull=never --network=none --read-only --tmpfs /tmp:rw,nosuid,nodev,size=128m \
  --cap-drop=ALL --security-opt=no-new-privileges --memory=1g --memory-swap=1g --cpus=2 \
  -w /src/packages/mcp --entrypoint /usr/local/bin/bun "$EDITOR_IMAGE" -e "$(cat write-probe.mjs)"
```

The write probe uses synthetic data only. It deliberately creates incomplete results in memory to demonstrate the two failure cases. The original documents never enter that probe. Repeat these checks on the packaged runner before enabling the replacement.
