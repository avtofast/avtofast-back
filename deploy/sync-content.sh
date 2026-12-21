#!/usr/bin/env bash
# Copies the question bank from a development database to the server: the
# content tables (questions, translations, tickets, road signs, the Rules'
# text) and the media in uploads/. Learner data (users, answers, sessions)
# is never copied.
#
#   deploy/sync-content.sh ubuntu@63.180.177.198 ~/.ssh/server.pem
#
# Run it from avtofast-back with the local database running (.env), after
# the first deploy has created the server's database. It loads only into an
# empty bank: replacing one would delete learners' answers that refer to it.
set -euo pipefail

TARGET=${1:?usage: deploy/sync-content.sh user@host [ssh-key]}
KEY=${2:-}
SSH=(ssh -o ServerAliveInterval=30)
[ -n "$KEY" ] && SSH+=(-i "$KEY")

TABLES=(question_packs questions question_translations tickets ticket_questions road_signs road_sign_questions legal_paragraphs)

set -a
# shellcheck disable=SC1091
. ./.env
set +a
export PGPASSWORD=$POSTGRES_PASSWORD

DUMP=$(mktemp -t avtofast-content-XXXXXX.sql)
trap 'rm -f "$DUMP"' EXIT

echo "==> Dumping ${#TABLES[@]} content tables from the local database"
args=()
for t in "${TABLES[@]}"; do args+=(--table="public.$t"); done
pg_dump -h "${POSTGRES_HOST:-localhost}" -p "${POSTGRES_PORT:-5432}" -U "$POSTGRES_USER" -d "$POSTGRES_DB" \
  --data-only --no-owner --no-privileges "${args[@]}" >"$DUMP"
# A newer pg_dump writes settings the server's Postgres 16 does not know.
sed -i '/^SET transaction_timeout/d' "$DUMP"
echo "    $(du -h "$DUMP" | cut -f1)"

echo "==> Loading it on $TARGET"
# The remote script reads the dump on stdin, wrapped in one transaction;
# its other queries get /dev/null so they cannot take part of the dump.
"${SSH[@]}" "$TARGET" "TABLES='${TABLES[*]}' bash -c '
set -euo pipefail
docker info >/dev/null 2>&1 && D=docker || D=\"sudo docker\"
cd /opt/avtofast
set -a; . ./.env; set +a
psql_() { \$D exec -i avtofast_postgres psql -v ON_ERROR_STOP=1 -q -U \"\$POSTGRES_USER\" -d \"\$POSTGRES_DB\" \"\$@\"; }
for t in \$TABLES; do
  n=\$(psql_ -At -c \"select count(*) from \$t\" </dev/null)
  if [ \"\$n\" != 0 ]; then
    echo \"The server already has \$n rows in \$t; nothing loaded.\" >&2
    exit 1
  fi
done
{
  echo \"BEGIN;\"
  # Foreign keys to local accounts (who reviewed a translation) are cleared below.
  echo \"SET LOCAL session_replication_role = replica;\"
  cat
  echo \"UPDATE public.question_translations SET reviewed_by = NULL;\"
  echo \"COMMIT;\"
} | psql_
echo \"    questions on the server: \$(psql_ -At -c \"select count(*) from questions\" </dev/null)\"
'" <"$DUMP"

echo "==> Copying uploads/ (images, videos)"
rsync -rtz --info=progress2 -e "${SSH[*]}" uploads/ "$TARGET:/opt/avtofast/uploads/"
# The API (an unprivileged user in its container) writes new uploads here.
"${SSH[@]}" "$TARGET" 'cd /opt/avtofast/uploads && chmod 777 . questions videos audios 2>/dev/null || sudo chmod 777 . questions videos audios'

echo "==> Done"
