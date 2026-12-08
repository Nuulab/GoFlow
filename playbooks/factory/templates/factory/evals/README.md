# Evals

One suite per role. A suite is a list of cases; each case is a small
repository state, a work order and what a correct run must (and must not)
produce. The eval harness (coming) runs each trial as an
ordinary job in a sandbox through the gateway and records the score per route,
so a route change (a new model, a new vendor) qualifies on evidence.

Rules:

- Agents never edit their own evals. Suites change only through a reviewed
  pull request; the required `goflow/evals` check runs every suite whose role
  installs a touched skill.
- Every judging role (validator, critic) has cases that must FAIL: a false
  pass is the costliest mistake the factory can make.

Files:

| File | Role |
| --- | --- |
| `planner.yaml` | planner (sa) |
| `implementer.yaml` | implementer (dev) |
| `fixer.yaml` | fixer |
| `validator.yaml` | validator (acceptance) |
| `critic.yaml` | critic |
| `cases/` | fixture repositories referenced by the suites |
