---
layout: default
title: Constraints
parent: Configuration
nav_order: 1
permalink: /constraints
---

# Constraints
{: .no_toc }

Constraint rules extend JSON Schema with cross-file and path-aware integrity checks.

## Table of contents
{: .no_toc .text-delta }

1. TOC
{:toc}

## Overview

Constraints are configured under each type's `constraints` array in `.datacur8`.
For validation error troubleshooting, see the [Conditions](/conditions) page.

Each constraint has:

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `type` | string | **yes** | Constraint kind (`unique`, `foreign_key`, `path_equals_attr`) |
| `id` | string | no | Optional stable identifier used in reporting |

## Selector Basics

Constraint selectors use the same JSONPath-like selector syntax:

- `$.id`
- `$.team.id`
- `$.items[*].id`

Path-based constraints use `path_selector` with one of:

- `path.file` (filename without extension)
- `path.parent` (direct parent folder)
- `path.ext` (normalized extension)
- `path.<capture>` from named regex groups in `match.include`

## Available Constraints

| Goal | Constraint |
|------|------------|
| Ensure IDs are never duplicated | `unique` |
| Ensure a value exists in another type | `foreign_key` |
| Ensure path naming matches data fields | `path_equals_attr` |

### `unique`

Use `unique` to prevent duplicate identifiers in one type, or duplicate values inside a single item. With `scope: type` (the default), every value yielded by a wildcard selector participates in the type-wide check, including duplicates within the same item. Use `scope: item` to check each item independently.

#### Attributes

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `type` | string | **yes** | — | Must be `unique` |
| `key` | string | **yes** | — | Selector for value(s) to check |
| `scope` | string | no | `type` | `type` = across all items, `item` = within each item |
| `case_sensitive` | boolean | no | `true` | String comparison mode |
| `id` | string | no | — | Optional identifier |

#### Example

```yaml
constraints:
  - type: unique
    key: "$.id"
```

### `foreign_key`

Use `foreign_key` to enforce referential integrity between types (for example, `service.teamId` must exist in `team.id`).

#### Attributes

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `type` | string | **yes** | Must be `foreign_key` |
| `key` | string | **yes** | Selector on the owning item |
| `references.type` | string | **yes** | Referenced type name |
| `references.key` | string | **yes** | Selector on referenced type items |
| `case_sensitive` | boolean | no | String comparison mode; defaults to `true` |
| `id` | string | no | Optional identifier |

#### Example

```yaml
constraints:
  - type: foreign_key
    key: "$.teamId"
    references:
      type: team
      key: "$.id"
```

Both `key` and `references.key` support wildcard selectors such as `$.teamIds[*]` and `$.aliases[*]`. Every selected owning value must match at least one selected referenced value. Missing fields and empty arrays yield no values to check; use the data schema to require fields or nonempty arrays. Set `case_sensitive: false` to compare strings without case distinctions.

Numeric keys use decimal notation consistently across input formats, so an integer ID such as `1000000` matches the same JSON/CSV number or filename value. Numeric comparison uses the parsed values; it cannot restore precision already lost by a format parser.

### `path_equals_attr`

Use `path_equals_attr` to enforce filename/folder conventions against data attributes.

Typical use cases:
- file name must match `id`
- folder name must match `teamId`
- named path capture must match an attribute

#### Attributes

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `type` | string | **yes** | — | Must be `path_equals_attr` |
| `path_selector` | string | **yes** | — | Path source (`path.file`, `path.parent`, `path.ext`, or `path.<capture>`) |
| `references.key` | string | **yes** | — | Selector on the same item |
| `case_sensitive` | boolean | no | `true` | String comparison mode |
| `id` | string | no | — | Optional identifier |

#### Example

```yaml
match:
  include:
    - "^configs/teams/(?P<team>[^/]+)/services/[^/]+\\.ya?ml$"
constraints:
  - type: path_equals_attr
    path_selector: "path.team"
    references:
      key: "$.teamId"
```

## JSONL / NDJSON record locations

Each JSONL/NDJSON object is a separate item. Type-scoped uniqueness applies
across all records, including multiple records in one file; item-scoped uniqueness
applies within each object. Foreign keys work across formats in either direction.
Constraint diagnostics retain the original file and one-based `line`; CSV `row`
remains zero-based. Path selectors always come from the source filename and its
captures. For example, two records in `data/team.ndjson` both have
`path.file = team`, regardless of their line numbers.
