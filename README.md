# Sternway

A local deployment platform that publishes a version from Git, measures it with real requests and, when it is bad, undoes it with a commit that says why.

*Sternway* is the movement of a ship backwards.

> **Status:** the foundation is ready. A cluster, Argo CD and a Git server are created with one command, and the cluster always returns to what Git says. The controller that judges each version is not written yet.

## Run it

You need Docker with 8 GB of memory. Everything else runs in a container with fixed versions.

```sh
docker compose run --rm platform up
```

| Address | What it is | User |
|---|---|---|
| http://argocd.localhost:4200 | Argo CD | `admin` |
| http://git.localhost:4200 | Git server that commands the cluster | `operator` |

The passwords are random for each cluster:

```sh
docker compose run --rm platform password argocd
docker compose run --rm platform password git
```

| Command | Does |
|---|---|
| `up` | Creates what is missing or turns on what is stopped. Safe to repeat or interrupt |
| `stop` | Turns off and keeps the data |
| `down` | Removes the cluster, its data and its state |
| `status` | Applications, memory and addresses |
| `verify` | Checks the platform in the real cluster |
| `sync` | Sends `platform/` to the Git server of the cluster |
| `kubectl` | Runs `kubectl` in this cluster only |

## How it works

```mermaid
flowchart LR
  TF[Terraform] -.->|creates once| ARGO & GIT
  subgraph Local Kubernetes cluster
    GIT[(Gitea)] -->|what should run| ARGO[Argo CD]
    ARGO -->|installs and corrects| GW[Traefik with Gateway API]
  end
  USER[Browser] -->|127.0.0.1:4200| GW
```

**Terraform stops where Git starts.** It creates only what must exist before Git can command: the cluster, Argo CD, the Git server and its password. Argo CD installs the rest from [`platform/`](platform). No object has two owners.

**The Git server lives in the cluster.** A robot will write commits there. This way it needs no GitHub token and does not write in this repository. The content of `platform/` is sent once, when that Git is empty.

**The state is not in this folder.** The Terraform state has the key of the cluster, so it stays in the Docker volume `sternway-state`. The Git password does not enter the state: it is an ephemeral value sent to a write-only attribute.

## Before you run it

- The container receives the Docker socket, which gives control over Docker. It is how kind creates a cluster. The commands act only on what is named `sternway`, and refuse to start beside another kind cluster.
- etcd does not wait for the disk, because a slow SSD stopped the cluster in the tests. After a power cut the cluster may need `down` and `up`, which removes its Git history.
- Everything listens on `127.0.0.1`, without HTTPS. This is a local laboratory, not a production installation.

## Tests

```sh
docker compose run --rm checks
```

Shell, Terraform, charts, manifests and every refusal of the command, with a false Docker. CI also creates the whole platform from zero, creates it again to prove that nothing changes, and runs `verify`. Another job stops the command in the middle, removes the cluster from outside and turns it off, and `up` has to recover each time ([`tests/interruptions.sh`](tests/interruptions.sh)).

## Versions

Kubernetes 1.37 in kind 0.33 · Argo CD 3.6 · Terraform 1.17 · Helm 4.3 · Traefik 3.8 with Gateway API 1.7 · Gitea 29. Images are fixed by digest.

## License

[Apache License 2.0](LICENSE)
