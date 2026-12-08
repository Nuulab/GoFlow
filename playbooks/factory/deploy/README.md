# Deploy

| File | What it runs |
| --- | --- |
| `Dockerfile` | One image with every GoFlow Factory binary present in the checkout (missing ones are skipped) |
| `docker-compose.minimal.yml` | One process: `goflow-server` with the factory, its file store and receipt key |
| `docker-compose.yml` | The full factory: `goflow-server`, `goflow-sandboxd`, Dragonfly, optional Postgres (`--profile postgres`), and the side services `goflow-modelgw`, `goflow-sentinel`, `goflow-egress`, `goflow-runner` and `goflow-laya` (`--profile planes`; each reads a config file from `./config/`) |
| `sandboxd.json` | `goflow-sandboxd` config: Docker socket and the allow-list policy (deny by default) |

From a GoFlow checkout:

```bash
cd playbooks/factory/deploy
export GOFLOW_API_KEY=$(openssl rand -hex 24)
docker compose -f docker-compose.minimal.yml up --build    # or: docker compose up --build
```

From the downloaded zip, point `GOFLOW_SRC` at a GoFlow checkout (the image
is built from source) or set `GOFLOW_IMAGE` to an image you built.

`goflow-sandboxd` needs the Docker socket and runs as root in its container;
on a real host run it as a dedicated account with rootless Docker or
`userns-remap`. Keep `sandboxd.json` strict: pin images
by digest (`imageDigests`) and drop `allowUnpinnedImages` outside development.
