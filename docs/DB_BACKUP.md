# Database backup (every 15 days)

`scripts/backup_db.sh` takes a compressed `pg_dump` of the database named in `.env` (`DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`, and `DB_SSL_ROOT_CERT` if set). It works for a database on the same machine or a managed one.

## What it does
1. Refuses to start if another backup is running, or if less than `MIN_FREE_MB` (default 5000) is free in the backup folder. A backup must never be what fills the disk.
2. Dumps to a `.partial` file, checks it can be read back (`pg_restore --list`), then renames it `mandi_YYYY-MM-DD_HHMMSS.dump`. A failed or empty dump is deleted, never kept.
3. Keeps the newest `KEEP` backups (default 4, about two months at one every 15 days) and deletes older `mandi_*.dump` files. It never touches other files.
4. Writes a log to `$BACKUP_DIR/backup.log`. Exit code 0 means a backup was made; anything else means it was not.

Files are readable by their owner only. The password is passed to `pg_dump` through the environment, never on the command line.

## Install (on the server, as the user that runs the app)
```bash
# 1. The client tools. The version must be the same as or newer than the database server's.
sudo apt-get install -y postgresql-client
pg_dump --version

# 2. Make the script runnable and the folder exist (cron's log needs it before the script runs)
chmod +x ~/locazar_server/updated/mandi-backend/scripts/backup_db.sh
mkdir -p ~/db_backups

# 3. Run it once by hand and check the result
~/locazar_server/updated/mandi-backend/scripts/backup_db.sh
ls -lh ~/db_backups
tail -5 ~/db_backups/backup.log

# 4. Schedule it
crontab -e
```
Add these two lines to the crontab:
```
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
0 2 1,16 * * /home/locazar_deploy/locazar_server/updated/mandi-backend/scripts/backup_db.sh >> /home/locazar_deploy/db_backups/cron.log 2>&1
```
That is 02:00 on the 1st and 16th of every month, so about every 15 days. Cron cannot do "exactly every 15 days"; `*/15` in the day field would run on the 1st, 16th and 31st, and then again the next day.

## Settings (optional, put them before the script path in the crontab line)
`BACKUP_DIR` (default `$HOME/db_backups`), `KEEP` (default 4), `MIN_FREE_MB` (default 5000), `ENV_FILE` (default `../.env` next to the script), `PGSSLMODE` (default `prefer`).

## Restore
```bash
# Into an empty database (create it first):
createdb -h HOST -U USER mandi_restored
pg_restore -h HOST -U USER -d mandi_restored --no-owner ~/db_backups/mandi_YYYY-MM-DD_HHMMSS.dump

# Look inside without restoring:
pg_restore --list ~/db_backups/mandi_YYYY-MM-DD_HHMMSS.dump | head
```
Restore into a **new** database first and check it before touching the live one.

## Know the limits
- **Same disk.** Backups in `~/db_backups` are on the same disk as the server. If the disk or machine is lost, they go with it. Copy them somewhere else (another server, object storage, or your laptop), for example with `scp` or `rclone` after each run.
- **Size.** Check how big the database is (`SELECT pg_size_pretty(pg_database_size('mandi'));`) and make sure `KEEP` times that fits comfortably on the disk.
- **Version mismatch.** If `pg_dump` is older than the server it refuses with "server version mismatch". The error is in `backup.log`. Install a newer `postgresql-client` (from the PostgreSQL apt repository).
- **No alert.** A failure is only in the log. Check `backup.log` after the first scheduled run, and now and then after.
