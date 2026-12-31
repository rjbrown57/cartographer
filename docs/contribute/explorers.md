# Building explorers

An explorer should define options for its source, namespace, and source ID; use the discovery context for external operations; build a deterministic complete snapshot; and expose one-shot and interval execution through the shared runner.

Use durable source-native identities for note IDs. Do not use timestamps or collection order in IDs or note content. Add source-specific provenance annotations without conflicting with the runner's ownership annotations.

Test initial discovery, unchanged output, source updates, source deletion, cancellation, source failures, and collisions with notes owned by another explorer. See the [explorer runtime contract](../integrate/explorers.md).
