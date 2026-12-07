# TODO

## Containers

* media with jellyfin and torrents
* splitwise alternative
* keeping a TODO/list app --> maybe Vikunja
* meal prep app -->  maybe Mealie or Tandoor
* bitwarden
* backups

## Backups

* Off-site backups to Cloudflare R2 via one small custom `backup` image: resticker + the receipts/packing `backup` binaries (built from source via compose `additional_contexts`)
  * `PRE_COMMANDS` snapshots the DBs, then restic uploads `./backups` to R2 (encrypted, retention via `RESTIC_FORGET_ARGS`)
  * Cron in compose (`BACKUP_CRON`), everything in config files: no systemd, no docker socket
  * Watch: run as uid 1000 (root-owned `-wal`/`-shm` would lock the apps out); failure alerting (healthchecks.io); test a restore

```yml
# containers/backup/Dockerfile — builds the app backup programs from source, adds them to resticker
FROM golang:1.27-alpine AS receipts
COPY --from=receipts-src . /src
RUN cd /src && CGO_ENABLED=0 go build -o /out/receipts-backup ./cmd/backup

FROM golang:1.27-alpine AS packing
COPY --from=packing-src . /src
RUN cd /src && CGO_ENABLED=0 go build -o /out/packing-backup ./cmd/backup

FROM mazzolino/restic:1.8.2
COPY --from=receipts /out/receipts-backup /usr/local/bin/
COPY --from=packing  /out/packing-backup  /usr/local/bin/

# docker-compose.yml
backup:
  build:
    context: ./containers/backup
    additional_contexts:
      receipts-src: ./containers/receipts
      packing-src: ./containers/packing
  environment:
    BACKUP_CRON: "0 3 * * *"
    PRE_COMMANDS: |-
      receipts-backup
      packing-backup
    RESTIC_BACKUP_SOURCES: /snapshots
    RESTIC_FORGET_ARGS: --keep-daily 7 --keep-weekly 4 --keep-monthly 12
  volumes:
    - ./containers/receipts/data:/data/receipts
    - ./containers/packing/data:/data/packing
    - ./backups:/snapshots
```

## Receipts

* Auto analyize uploaded pdfs and pull data from it
* When taking a picture from a receipt, pull the receipt out as a pdf without the background, like geniusScan like
