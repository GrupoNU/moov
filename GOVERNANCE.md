# Governance

This document says who decides what in Moov Mail, how those decisions are
recorded, and what you can expect from the people making them. It is short on
purpose: the project is young and has one maintaining organization, and a
governance document should describe what is true rather than what might be
true one day.

## Who maintains Moov

Moov Mail is maintained by **NU Desarrollos Conscientes** (Grupo NU), through
the [`GrupoNU`](https://github.com/GrupoNU) GitHub organization. Grupo NU
started the project, runs it in production for its own mail, and holds the
copyright on the code it wrote. Contributors keep the copyright on theirs: there
is no CLA, only the [Developer Certificate of Origin](CONTRIBUTING.md#sign-off-dco).

### Maintainers

| Who | Role |
|---|---|
| NU Desarrollos Conscientes (`@GrupoNU`) | Project lead: architecture, releases, security response, final say on scope |

Maintainers are listed here by the GitHub organization rather than by personal
handle; the organization's members with write access to this repository act as
maintainers. When people outside Grupo NU become maintainers (see below), they
are added to this table by name.

Maintainers review and merge pull requests, triage issues, cut releases, handle
security reports under [SECURITY.md](SECURITY.md), and enforce the
[Code of Conduct](CODE_OF_CONDUCT.md).

## How decisions are made

**Decisions are written down before they are coded, and the record lives in the
repository.** A decision that cannot be traced from the code is a decision
nobody can safely revisit.

- **Architecture** is decided in an ADR under [`docs/adr/`](docs/adr/).
  [ADR-001](docs/adr/ADR-001-arquitectura.md) is the accepted architecture
  and everything else is downstream of it. Changing a principle it states
  (Mailcow is never modified; Dovecot is the source of truth; standard JMAP)
  takes a new ADR, not a pull request.
- **Subsystems** are specified in L2 documents under
  [`docs/specs/`](docs/specs/), with acceptance criteria that become test
  names. Programs that span subsystems are L3 documents. A specification
  records the arbitrations it made and the alternatives it rejected.
- **Product scope** — what belongs in Moov at all — is judged against
  [the Gmail canon](docs/research/06-gmail-canon.md), and what was deliberately
  not built is listed with its reason in §6 of the
  [L3 plan](docs/specs/L3-gmail-class-plan.md).
- **Everyday changes** are decided in the pull request: a maintainer's approval
  and green CI merge it.

For anything beyond a bug fix or a small improvement, **open an issue first**.
That is where a proposal is discussed in public, and where a maintainer will
say whether it needs a specification, an ADR, or just a pull request. When
contributors disagree, the maintainers decide, and they write the reason in the
issue so the decision can be challenged later on its merits. The criteria they
apply, in order: the non-negotiable invariants in
[CONTRIBUTING.md](CONTRIBUTING.md); the user's mail and security; measured
evidence over opinion; the published standards (JMAP, IMAP, Sieve) over
anything homegrown.

## What to expect, honestly

Moov is maintained by a small team alongside its other work. We would rather
state modest commitments and keep them than publish ambitious ones and miss
them.

| | Target |
|---|---|
| Security reports | As in [SECURITY.md](SECURITY.md): acknowledged within 3 business days, assessed within 7 |
| Conduct reports | Acknowledged within 3 business days |
| New issues and pull requests | Best effort; we aim for a first response within two weeks |
| Releases | When there is something worth releasing; security fixes as patch releases on the latest minor (see [SECURITY.md](SECURITY.md#supported-versions)) |

There is no commercial support commitment attached to the open source project,
and no guaranteed timeline for feature requests.

## Becoming a contributor, and a maintainer

Anyone can contribute: read [CONTRIBUTING.md](CONTRIBUTING.md), open an issue,
send a pull request. There is no membership to apply for.

Maintainership is earned by sustained, high-quality work and judgment, shown in
public: several merged pull requests in an area, good reviews of other people's
changes, and an understanding of the invariants that protect users' mail. An
existing maintainer proposes the new maintainer in an issue; the project lead
decides, and the decision and the scope (whole project or one area, such as the
PWA or the sync engine) are recorded in this file. A maintainer who has been
inactive for a long time may be moved to an emeritus list, with thanks.

## Changing this document

This document changes through a pull request like any other, approved by the
project lead. As the set of maintainers grows beyond one organization, the
decision process is expected to grow with it, and that change will be made here
in public.
