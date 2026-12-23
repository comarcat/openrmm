# Contributing to OpenRMM

Thanks for wanting to help. This page covers the one thing you need before your
first pull request — the CLA — and then how to actually get the thing running
and tested.

## Before your first pull request

### Sign the CLA (once)

OpenRMM is released under the AGPL-3.0. So that its terms can change later
without asking every past contributor, one party has to hold the rights to the
whole codebase, which is what the [Contributor License Agreement](CLA.md)
establishes. You keep the copyright in your work; you grant a licence broad
enough to include relicensing.

Signing takes one pull request and covers everything you contribute afterwards.
It needs no e-mail address, and a pseudonym is fine —
[the instructions are at the end of the CLA](CLA.md#how-to-sign).

If the CLA is a problem for you, say so in an issue before writing code. It is a
reasonable thing to object to, and a conversation beforehand is cheaper than a
pull request nobody can merge.

## Getting it running

See [`docs/02-getting-started`](docs/02-getting-started.md). The short version:

```bash
docker compose up -d          # server, console and Postgres
```

## Running the tests

```bash
make test                     # Go
cd openrmm && npm test        # console
```

**That is not the whole suite.** Most of what verifies access scope, the approval
gates, migrations and the alert lifecycle is database-backed, and those tests
`t.Skip` without a database — so a green run without one proves much less than it
appears to:

```bash
export RMM_TEST_DATABASE_URL='postgres://rmm:rmm@localhost:5432/rmm_test?sslmode=disable'
make test
```

On a pull request only the *Database migrations* workflow sets
`RMM_TEST_DATABASE_URL`. It runs every package against PostgreSQL when the change
touches Go code or the schema; the Go tests of the *CI* workflow skip the
integration tests. Run them locally before you trust a change to anything
security-relevant.

New database-backed tests should take a schema of their own through
`storetest.NewSchema`, not truncate shared tables — a truncate reaches into
whatever another package is doing at the time.

## What tends to get a pull request merged

**Say why, not just what.** The commit message and the code comments should
explain the reasoning that is not visible in the diff. A comment that restates
the line below it costs a reader time; one that explains why the obvious approach
was wrong saves it.

**Cover the behaviour, not the function.** A test that passes whether or not the
guard exists is not covering the guard. If you are adding one, try breaking it on
purpose and confirm a test fails.

**Respect the guardrails.** The AI and MCP surfaces cannot execute anything: they
propose jobs that a human approves, and they create configuration disabled and
awaiting review. If a change touches those paths, read
[`docs/07-guardrails-security`](docs/07-guardrails-security.md) first and say in
the pull request how the change preserves them.

**Migrations are immutable.** Add a new numbered file; never edit one that has
shipped. Mirror the change into `db/schema.sql` — a test compares the two.

**Keep the docs true.** If a change makes a statement in `docs/` wrong, fix it in
the same pull request. A stale document is worse than a missing one, because
people act on it.

## Reporting a security issue

Please do **not** open a public issue — see [`SECURITY.md`](SECURITY.md) for how
to report one privately.
