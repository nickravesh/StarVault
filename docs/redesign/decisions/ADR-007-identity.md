# ADR-007: Identity: GitHub numeric ids, with the folder as a separate mapping

**Status:** accepted (revised after critique) · **Requirements:** R1, R8, R11 · **Lesson:** brief lesson 4

## Context

The prototype identified repos by `owner/name` (`name TEXT UNIQUE`, data-model.md). A rename or transfer would create a second row, and the old row would look as if it had vanished.

## Decision

- **Repos.** `Repo.github_id` is the identity. It's resolved when a repo is added, including manual adds by URL. `full_name` is a mutable attribute, and Activity records old names.
- **Sources.** `Source.github_user_id` is the identity, so a profile login rename doesn't break a source.
- **Folders.** `folder` is a separate, validated, unique mapping (system design §5.2). It's assigned once and changes only by an explicit **Move folder**, offered on rename, because editors may have the old path open. Case-insensitive collisions get a ` (2)` suffix.
- **Before every fetch**, the repo's id must match the id of the name being fetched. The clone URL is always built from the API's `full_name`.
- **Re-registered names** ("repo-jacking"). A different id at a known name is a different repo. It's never merged into an existing or preserved copy. If starred, it gets its own folder.
- **The CLI's `path`** resolves current and former names, so scripts survive renames.
- Events, API calls and the UI refer to repos by internal id, never by name. That fixes the prototype's name-keyed events (principles P7).
