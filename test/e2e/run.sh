#!/bin/sh
# Runs the end-to-end checks on a throwaway stack: real containers, real CLIs and real
# git, with a fake model in place of the paid APIs. No keys and no spend.
#
#   test/e2e/run.sh [section,section...]    # default: every section
#
# Needs Docker, Go, git and Python. The stack has its own network, ports, image tags and
# volume, so it can run beside a deployment. Agent containers are the exception: they're
# named by ID alone, so this refuses to start if any exist.

set -eu
cd "$(dirname "$0")/../.."

export CLAUDIA_URL=http://127.0.0.1:18090
export CLAUDIA_PASSWORD=e2e-password
export E2E_CONTROL=claudia-e2e
export E2E_NETWORK=claudia-e2e
export E2E_GATEWAY=10.78.0.1
export E2E_AGENT_IMAGE=claudia-agent:e2e
volume=claudia-e2e-data

if { docker ps -a --format '{{.Names}}'; docker volume ls -q; } | grep -q '^claudia-agent-[0-9]'; then
	echo "Agent containers or volumes already exist, and this would reuse their names." >&2
	exit 1
fi

tmp=$(mktemp -d)
fake=
cleanup() {
	status=$?
	trap - EXIT INT TERM
	[ "$status" = 0 ] || docker logs --tail 50 "$E2E_CONTROL" 2>&1 || true
	[ -z "$fake" ] || kill "$fake" 2>/dev/null || true
	docker rm -f "$E2E_CONTROL" >/dev/null 2>&1 || true
	# Only what's on this network, so a deployment's agents are never touched.
	for name in $(docker ps -a --filter "network=$E2E_NETWORK" --format '{{.Names}}'); do
		docker rm -f "$name" >/dev/null && docker volume rm "$name" >/dev/null || true
	done
	docker volume rm "$volume" >/dev/null 2>&1 || true
	docker network rm "$E2E_NETWORK" >/dev/null 2>&1 || true
	rm -rf "$tmp"
	exit "$status"
}
trap cleanup EXIT INT TERM

echo "Building"
go build -o "$tmp/fakemodel" ./test/fakemodel
docker build -q -t claudia:e2e . >/dev/null
docker build -q -t "$E2E_AGENT_IMAGE" -f Dockerfile.agent . >/dev/null

git init -q --bare -b main "$tmp/git/repo.git"
git init -q -b main "$tmp/seed"
echo seed >"$tmp/seed/seed.txt"
git -C "$tmp/seed" add seed.txt
git -C "$tmp/seed" -c user.name=e2e -c user.email=e2e@localhost -c commit.gpgsign=false commit -qm seed
git -C "$tmp/seed" push -q "$tmp/git/repo.git" main

docker network create --subnet 10.78.0.0/24 --gateway "$E2E_GATEWAY" \
	-o com.docker.network.bridge.enable_icc=false "$E2E_NETWORK" >/dev/null
"$tmp/fakemodel" -addr "$E2E_GATEWAY:9999" -log "$tmp/fake.jsonl" -git "$tmp/git" 2>"$tmp/fakemodel.err" &
fake=$!
docker run -d --name "$E2E_CONTROL" \
	-p 127.0.0.1:18090:8080 -p "$E2E_GATEWAY:8081:8081" \
	-v /var/run/docker.sock:/var/run/docker.sock -v "$volume:/data" \
	-e CLAUDIA_PASSWORD -e CLAUDIA_INSECURE_HTTP=1 \
	-e "CLAUDIA_MCP_URL=http://$E2E_GATEWAY:8081/mcp" \
	-e "CLAUDIA_AGENT_IMAGE=$E2E_AGENT_IMAGE" -e "CLAUDIA_AGENT_NETWORK=$E2E_NETWORK" \
	claudia:e2e >/dev/null

i=0
until curl -fs -o /dev/null -m 2 "$CLAUDIA_URL"; do
	i=$((i + 1))
	[ "$i" -lt 30 ] || { echo "The control plane didn't start." >&2; exit 1; }
	sleep 1
done

python3 -u test/e2e/e2e.py "$tmp/fake.jsonl" "$tmp/git" "$@"
