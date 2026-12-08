# Side-service configs

`docker compose --profile planes up` mounts one file from this folder into each
side service. Write the ones you run; the docs pages have complete examples.

| File | Service | Docs |
| --- | --- | --- |
| `modelgw.yaml` | `goflow-modelgw serve -config` | `docs/content/docs/guide/factory-model-plane.mdx` |
| `sentinel.yaml` | `goflow-sentinel -config` | `docs/content/docs/guide/factory-trusted-core.mdx` |
| `egress.json` | `goflow-egress -config` (check it with `-check`) | `docs/content/docs/guide/factory-runner-plane.mdx` |
| `runner.json` | `goflow-runner -config` | `docs/content/docs/guide/factory-runner-plane.mdx` |

`goflow-laya` needs no file: it starts with the embedded starter catalogue.
A missing file makes Docker create an empty directory in its place and the
service exits, so write the file before starting its service.
