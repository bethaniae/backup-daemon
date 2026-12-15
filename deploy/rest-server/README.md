# rest-server for Backup Manager

This runs [rest-server](https://github.com/restic/rest-server) behind an existing
Cloudflare Tunnel. It gives Backup Manager a stable HTTPS endpoint with no SSH,
no SSH keys, and no host-key prompts.

The container listens on `127.0.0.1` only. Cloudflare Tunnel connects to it from
the same host, so the rest-server port is never exposed to the network directly.

## 1. Configure

```sh
cd deploy/rest-server
cp .env.example .env
$EDITOR .env
```

Set `RESTIC_DATA_DIR` to the directory that holds your restic repositories. For
example, if your repository is `/srv/restic/myrepo`, set:

```dotenv
RESTIC_DATA_DIR=/srv/restic
```

The URL for that repository will be:

```text
https://restic.example.com/myrepo/
```

If you already have a repository made over SFTP, keep it where it is. rest-server
uses the same on-disk layout, so no re-upload is needed.

## 2. Start

```sh
docker compose up -d
```

Create the REST user:

```sh
docker compose exec rest-server create_user backup
```

This writes `.htpasswd` into `RESTIC_DATA_DIR`. Back it up with the repository.
rest-server reads it per request, so the running container picks up the new user
without a restart.

## 3. Add the Cloudflare Tunnel hostname

In the Cloudflare Zero Trust dashboard, open **Networks → Tunnels → your tunnel →
Public Hostname → Add a public hostname**:

| Field | Value |
|---|---|
| Subdomain | `restic` |
| Domain | `example.com` |
| Service type | `HTTP` |
| Service URL | `127.0.0.1:8000` |

If `cloudflared` runs in Docker instead of on the host, `127.0.0.1` is the
cloudflared container, not the host. Put both containers on the same Docker
network and use `http://rest-server:8000`, or use `host.docker.internal`.

### Cloudflare Access

restic cannot send Cloudflare Access service-token headers. If a wildcard Access
application covers `restic.example.com`, restic will receive a login redirect and
fail.

Easiest fix: add a **Bypass** policy for this hostname, or do not put it behind
Access. rest-server's own basic auth protects it instead. TLS is still provided by
Cloudflare at the edge.

## 4. Test it

```sh
export RESTIC_REST_USERNAME=backup
export RESTIC_REST_PASSWORD='the-rest-server-password'

restic -r rest:https://restic.example.com/myrepo/ snapshots
```

If the repository is new:

```sh
restic -r rest:https://restic.example.com/myrepo/ init
```

`init` asks for the restic **repository password**, which is separate from the
rest-server password. That is the password Backup Manager stores in its
**Password** field.

## 5. Point Backup Manager at it

In the **Source location** field, enter:

```text
rest:https://restic.example.com/myrepo/
```

Enter the rest-server user in **REST username** and its password in
**REST password** in the source editor. The app stores both in the OS
credential store when one is available. You can also set
`RESTIC_REST_USERNAME` / `RESTIC_REST_PASSWORD` in the app's environment.

The app's **Password** field is the restic repository password, not the
rest-server password. Credentials embedded in the URL still work and are moved
to the credential store on first load:

```text
rest:https://backup:the-rest-server-password@restic.example.com/myrepo/
```

URL-encode special characters in an embedded password. No SSH keys or host-key
confirmation are needed for `rest:` sources.

## Security notes

- `--append-only` is enabled. It allows new backups but blocks deleting or
  modifying existing repository data. This is a strong ransomware safeguard.
- Rest-server basic auth is the gate for the tunnel. Use a long random password.
- The restic repository remains encrypted end-to-end with its own password.
- Keep `RESTIC_DATA_DIR` and `.htpasswd` backed up. Losing `.htpasswd` only means
  recreating the REST user; losing the restic repository password means losing
  the backups.

## Cloudflare limits

- The Free/Pro plan limits request bodies to 100 MB. Restic's default pack size
  is 16 MiB, so this is normally fine. Do not raise restic's pack size above
  100 MiB.
- Cloudflare has a 100-second origin timeout. If large uploads produce `524`
  errors, lower restic's pack size or improve the upload link.

## Updating rest-server

The compose file pins `restic/rest-server:0.14.0` for reproducible upgrades.
To update, change the tag in `compose.yaml`, then run:

```sh
docker compose pull
docker compose up -d
```
