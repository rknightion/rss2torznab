---
description: Install rss2torznab from its container image, write the configuration for your site, start it and confirm that the first feed poll has stored releases.
kind: guide
reader: operator
---

# Getting started

This page takes you from nothing to a running rss2torznab with stored releases. You need Docker and the feed id and RSS key from your site. [Connect Prowlarr and Sonarr](connecting-prowlarr-and-sonarr.md) covers the next step.

## Before you start

Your site's RSS address has the form `<base_url>/rss/<feed id>.<rss key>`. You need three values from it:

- `site.base_url`, the site's address. It must use https.
- The feed id, which goes in `feeds[].id`.
- The RSS key, which goes in `RSS2TORZNAB_SITE__RSS_KEY`. Treat it as a password: anyone who holds it can read your feed and download torrents as you.

You also need the site's category names and type labels exactly as they appear in the feed. Open the feed in a browser or read a few items in your RSS reader to see them. Each item's description reads `<category> / <type> / <size>`.

## Install with Compose

The repository ships an example Compose file and an example configuration. Copy both into a new directory and keep the paths below, because the Compose file mounts them there.

```sh
mkdir -p rss2torznab/config rss2torznab/data
cd rss2torznab
curl -fsSL -o compose.yml https://raw.githubusercontent.com/rknightion/rss2torznab/main/examples/compose.yml
curl -fsSL -o config/config.yaml https://raw.githubusercontent.com/rknightion/rss2torznab/main/examples/config.example.yaml
```

The example Compose file runs the container as user `1000:1000` with a read-only root file system, mounts `./data` at `/data` and `./config` at `/config` (read-only), and joins an external Docker network named `arr`. Make `./data` writable by that user. Create the network with `docker network create arr`, or change `networks` to the network that Prowlarr and Sonarr share. The service name `rss2torznab` is the host name those containers use.

### Write the secrets

Put the two required secrets in `.env` next to `compose.yml`, and keep the file private. The API key must be at least 32 characters. Replace `PLACEHOLDERKEY` with your RSS key.

```sh
umask 077
cat > .env <<EOF
RSS2TORZNAB_API_KEY=$(openssl rand -hex 24)
RSS2TORZNAB_SITE__RSS_KEY=PLACEHOLDERKEY
EOF
```

The API key is what Prowlarr, Sonarr and the [web interface](web-interface.md) use to sign in. Changing it later ends every web session. [Configuration](configuration.md#how-configuration-is-read) lists the other ways to supply a secret, including `<VAR>_FILE` paths.

### Edit the configuration

Open `config/config.yaml` and replace every placeholder:

- `site.base_url`: your site's https address.
- `site.release_group`: letters and digits only. It is appended to every rewritten title.
- `site.categories`: the category names as the feed writes them, each with a numeric id. Those ids are what `site.exclude_categories` and an [import](import-format.md) refer to.
- `site.types`: the type labels as the feed writes them, each mapped to a Torznab category (`5030` for SD, `5040` for HD, `5045` for UHD). A type that is not listed here is never served.
- `feeds[].id`: the feed id from your RSS address.
- `public_url`: how Prowlarr reaches this service. The example value, `http://rss2torznab:8080`, works when Prowlarr is on the same Docker network.

Every key, default and floor is in [Configuration](configuration.md). The title rules (`title_strip`, `country_tags`, `daily_categories`, `part_as_episode`) need your site's own conventions, so read [How titles are normalised](title-normalisation.md) before you tune them.

### Start the service

```sh
docker compose up -d
docker compose logs -f rss2torznab
```

The log is JSON, one object per line. A line with `"msg":"rss2torznab started"` means the configuration was accepted and the server is listening. A configuration error stops the container with a line that names the key, for example `api_key: required, at least 32 characters`. [Troubleshooting](troubleshooting.md#the-container-stops-at-start-up) lists the messages.

## Check the first poll

The first poll happens 2 to 10 minutes after start. After a restart, the schedule saved in the database applies instead, so the first poll can be later. When it succeeds the log shows `"msg":"feed polled"` with the number of items and how many were new.

To read the health report from the host, uncomment the `ports` entry in `compose.yml` and run `docker compose up -d` again. Use HTTPS in front of the port when the host is not on a trusted network, because the API key travels in the clear over plain HTTP.

```sh
curl -s http://localhost:8080/health
```

```json
{"store":"ok","feeds":{"latest":412.5},"gate":{"blocked_until":null,"reason":"","auth_failed":false},"catalogue":"off"}
```

`feeds` maps each feed to the seconds since its last successful poll. A value of `null` means the feed has not polled successfully yet. The endpoint needs no API key. [Torznab API](torznab-api.md#health) describes every field.

You can also run the container's own probe, which exits 0 when `/health` answers 200:

```sh
docker compose exec rss2torznab /rss2torznab healthcheck
```

Once feeds show a recent poll, open the [web interface](web-interface.md) to see the stored releases, then [connect Prowlarr and Sonarr](connecting-prowlarr-and-sonarr.md).

## Upgrade

Pull the image and recreate the container. The data directory keeps your store, and the database schema is migrated when the service starts.

```sh
docker compose pull
docker compose up -d
```

If the title rules changed in the new version, the service rewrites the stored search keys in the background while it serves. No action is needed.

## Run without Docker

You can build the binary with Go and Node. `just build` builds the web interface and writes `bin/rss2torznab`. A binary built with plain `go build` has no web interface until `just web-build` has run; its web address answers with a message that says so. The binary reads the same configuration file and environment variables.

```sh
just build
RSS2TORZNAB_API_KEY=<at least 32 characters> RSS2TORZNAB_SITE__RSS_KEY=<your rss key> \
  bin/rss2torznab serve --config config.yaml
```

Set `data_dir` to a writable directory, because the default is `/data`.
