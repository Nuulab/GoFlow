# Security policy

## Supported versions

| Version | Security fixes |
| --- | --- |
| 0.2.x | Yes |
| < 0.2 | No: please upgrade |

## Reporting a vulnerability

Please **don't open a public issue** for security problems. Report them privately through GitHub: [Report a vulnerability](https://github.com/nuulab/goflow/security/advisories/new) (Security tab → Advisories → Report a vulnerability).

Include what is affected (package, endpoint or command), the GoFlow version, steps to reproduce, and the impact you expect. We aim to acknowledge reports within 3 business days and to agree on a fix and disclosure date with you. We credit reporters in the advisory unless you'd rather stay anonymous.

Areas we especially want to hear about: authentication (`GOFLOW_API_KEY`, console sessions, Workflow Kit tenant tokens), sandboxing (shell tool, code mode, custom tools, factory sandboxes and egress), secret handling, and the signed receipts and audit chain.
