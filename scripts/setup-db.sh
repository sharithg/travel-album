#!/bin/sh
# Creates the travel_album role and database on the already running Postgres
# server, writes .env and adds any missing MinIO settings and TOKEN_KEY. Safe to run
# again; it never changes a line already in .env. It touches nothing else there, and
# stops rather than change a role or database it did not create.
set -eu
cd "$(dirname "$0")/.."

container=${PG_CONTAINER:-flashcards-postgres-1}
port=${PG_PORT:-5432}
name=travel_album

# Runs SQL from stdin as the container's own admin user.
admin() {
	docker exec -i "$container" sh -c 'psql -X -q -t -A -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres'
}
ask() { echo "$1" | admin; }

have_role=$(ask "SELECT count(*) FROM pg_roles WHERE rolname = '$name'")
have_db=$(ask "SELECT count(*) FROM pg_database WHERE datname = '$name'")

# A .env naming this role is the record that this script set things up.
ours=no
if [ -f .env ] && grep -q "^DATABASE_URL='postgres://$name:" .env; then ours=yes; fi

if [ "$ours" = no ]; then
	if [ "$have_role" != 0 ] || [ "$have_db" != 0 ]; then
		echo "A role or database called $name already exists and .env does not record it. Stopping." >&2
		exit 1
	fi
	if [ -f .env ]; then
		echo ".env exists without a DATABASE_URL for $name. Move it aside and run again." >&2
		exit 1
	fi
	password=$(openssl rand -hex 24)
	umask 077
	cat >.env <<EOF
# Local development only. Written by scripts/setup-db.sh; git-ignored.
# For running on this machine.
DATABASE_URL='postgres://$name:$password@localhost:$port/$name?sslmode=disable'
# For the app container.
DOCKER_DATABASE_URL='postgres://$name:$password@host.docker.internal:$port/$name?sslmode=disable'
# For the tests, which each use a throwaway schema.
TEST_DATABASE_URL='postgres://$name:$password@localhost:$port/$name?sslmode=disable'
EOF
else
	password=$(sed -n "s|^DATABASE_URL='postgres://$name:\([^@]*\)@.*|\1|p" .env)
	case $password in
	'' | *[!0-9a-f]*)
		echo "The password in .env is not one this script generated; set up the server by hand." >&2
		exit 1
		;;
	esac
fi

if [ "$have_role" = 0 ]; then
	# Sent on stdin so the password is not in any process list.
	echo "CREATE ROLE $name LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '$password';" | admin
	echo "created role $name"
fi
if [ "$have_db" = 0 ]; then
	ask "CREATE DATABASE $name OWNER $name"
	echo "created database $name"
fi
echo "database $name is ready"

# MinIO and S3 settings: appended if missing. Existing lines are never changed.
add() {
	grep -q "^$1=" .env || {
		printf "%s='%s'\n" "$1" "$2" >>.env
		echo "added $1 to .env"
	}
}
value() { sed -n "s/^$1=//p" .env | head -n 1 | sed "s/^['\"]//; s/['\"]\$//"; }
[ -z "$(tail -c 1 .env)" ] || echo >>.env

add MINIO_ROOT_USER "$name"
add MINIO_ROOT_PASSWORD "$(openssl rand -hex 24)"
minio_user=$(value MINIO_ROOT_USER)
minio_password=$(value MINIO_ROOT_PASSWORD)
add S3_ENDPOINT http://localhost:9000
add S3_REGION us-east-1
add S3_BUCKET travel-album
add S3_ACCESS_KEY_ID "$minio_user"
add S3_SECRET_ACCESS_KEY "$minio_password"
add TEST_S3_ENDPOINT http://localhost:9000
add TEST_S3_ACCESS_KEY_ID "$minio_user"
add TEST_S3_SECRET_ACCESS_KEY "$minio_password"
# Encrypts the stored Google Drive token.
add TOKEN_KEY "$(openssl rand -base64 32)"
