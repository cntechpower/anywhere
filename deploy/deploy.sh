#!/bin/bash
# Deploy a built artifact to a remote host (managed by systemd) and roll the
# Kubernetes agent image.
#
# Required environment:
#   DEPLOY_HOST      ssh target, e.g. root@server.example.com
#   ARTIFACT         local path to anywhere-latest.tar.gz
#   AGENT_IMAGE      full image reference, e.g. registry.example.com/anywhere-agent:abc123
# Optional:
#   REMOTE_DIR       install directory on the host (default /usr/local/anywhere)
#   K8S_NAMESPACE    namespace of the agent deployment (default private)
#   SYSTEMD_SERVICE  systemd unit name on DEPLOY_HOST (default anywhered)
#   HEALTHCHECK_URL  readiness probe URL checked on DEPLOY_HOST (default https://127.0.0.1:1114/readyz)
set -euo pipefail

: "${DEPLOY_HOST:?set DEPLOY_HOST}"
: "${ARTIFACT:?set ARTIFACT}"
: "${AGENT_IMAGE:?set AGENT_IMAGE}"

REMOTE_DIR=${REMOTE_DIR:-/usr/local/anywhere}
K8S_NAMESPACE=${K8S_NAMESPACE:-private}
SYSTEMD_SERVICE=${SYSTEMD_SERVICE:-anywhered}
HEALTHCHECK_URL=${HEALTHCHECK_URL:-https://127.0.0.1:1114/readyz}
timestamp=$(date +%Y%m%d%H%M%S)
backup_dir="${REMOTE_DIR}_${timestamp}"

echo "Rolling agent image to ${AGENT_IMAGE}"
kubectl -n "${K8S_NAMESPACE}" set image deployment/anywhere-agent anywhere-agent="${AGENT_IMAGE}"

echo "Uploading ${ARTIFACT} to ${DEPLOY_HOST}"
scp "${ARTIFACT}" "${DEPLOY_HOST}:/tmp/anywhere-latest.tar.gz"

echo "Installing on ${DEPLOY_HOST}:${REMOTE_DIR} via systemd (${SYSTEMD_SERVICE})"
ssh "${DEPLOY_HOST}" \
  REMOTE_DIR="${REMOTE_DIR}" \
  BACKUP_DIR="${backup_dir}" \
  SYSTEMD_SERVICE="${SYSTEMD_SERVICE}" \
  HEALTHCHECK_URL="${HEALTHCHECK_URL}" \
  'bash -s' <<'EOF'
set -euo pipefail

if [ -d "${REMOTE_DIR}" ]; then
  mv "${REMOTE_DIR}" "${BACKUP_DIR}"
  mkdir -p "${REMOTE_DIR}"
  # Keep runtime state and TLS credentials across upgrades.
  cp "${BACKUP_DIR}/anywhered.json" "${REMOTE_DIR}/anywhered.json" 2>/dev/null || true
  cp "${BACKUP_DIR}/proxy.db"* "${REMOTE_DIR}/" 2>/dev/null || true
  if [ -d "${BACKUP_DIR}/credential" ]; then
    cp -a "${BACKUP_DIR}/credential" "${REMOTE_DIR}/credential"
  fi
fi

mkdir -p "${REMOTE_DIR}"
tar -xf /tmp/anywhere-latest.tar.gz -C "${REMOTE_DIR}"
rm -f /tmp/anywhere-latest.tar.gz

if [ -f "${REMOTE_DIR}/deploy/anywhered.service" ] && [ ! -f "/etc/systemd/system/${SYSTEMD_SERVICE}.service" ]; then
  cp "${REMOTE_DIR}/deploy/anywhered.service" "/etc/systemd/system/${SYSTEMD_SERVICE}.service"
  systemctl daemon-reload
  systemctl enable "${SYSTEMD_SERVICE}"
fi

systemctl restart "${SYSTEMD_SERVICE}"

ready=0
for _ in $(seq 1 15); do
  if curl -skf --max-time 2 "${HEALTHCHECK_URL}" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 1
done

if [ "${ready}" -ne 1 ]; then
  echo "ERROR: ${SYSTEMD_SERVICE} failed readiness check (${HEALTHCHECK_URL}), rolling back to ${BACKUP_DIR}" >&2
  if [ -d "${BACKUP_DIR}" ]; then
    rm -rf "${REMOTE_DIR}"
    mv "${BACKUP_DIR}" "${REMOTE_DIR}"
    systemctl restart "${SYSTEMD_SERVICE}" || true
  fi
  exit 1
fi

echo "${SYSTEMD_SERVICE} is ready"
EOF

echo "Waiting for the agent to reconnect"
sleep 5
ssh "${DEPLOY_HOST}" "cd '${REMOTE_DIR}' && ./bin/anywhered agent list"
