#!/usr/bin/env bash
# FR-G3 repeatable gate: prove the validator loads its Da Vinci IGs OFFLINE and
# that $validate can RESOLVE those profiles. Offline is enforced BY CONSTRUCTION:
# the validator runs on an --internal docker network (no egress), so if any IG — or
# a transitive dependency — were not baked, $validate?profile=<canonical> reports
# "Invalid profile. Failed to retrieve profile with url=...". Pass criterion: all
# three Da Vinci profiles (PAS/DTR/CDex) RESOLVE with the network isolated. A bare
# OperationOutcome is NOT sufficient — HAPI returns one even when the profile
# silently failed to load. After health, the same strict PAS verdict corpus is
# asserted repeatedly through the historical 100-second first-use window.
#
# Per-line validator images: the Dockerfile bakes one image PER contract line
# (ARG SHN_IG_LINE=2.0|2.1|2.2). This script builds all three and
# probes 2.0 (unchanged default) + 2.2 (the RI-facing line); the 2.1 build is
# asserted but its probe is SKIPPED by default, because three offline-IG-indexing
# boots — not the builds — are what makes this gate expensive to run everywhere.
# Set SHN_VALIDATOR_VERIFY_PROBE_2_1=1 to also probe 2.1.
#
# Readiness is proved through the image's OWN /healthcheck (the binary every task
# definition and compose file runs), not through /metadata alone: the probe reports
# healthy only once the lane's $validate is warm (healthcheck.go), so this gate also
# asserts what that buys — a FRESH lane's first real $validate, on a warmed profile
# and on a never-touched one, answers inside the consumers' 30s client budget
# (FIRST_VALIDATE_BUDGET_SECS). Before the warm-up a cold first call took ~47s and
# every fail-closed consumer timed out.
set -euo pipefail

# Self-locating and self-contained: the build context, the probe fixtures AND the
# SHN-authored IG package the Dockerfile COPYs (shnig/shn.fhir.carry-*.tgz — see
# that directory's README.md for why it is a committed build input) all live in
# this script's own directory. Nothing above it is read, so the gate runs
# unchanged from a bare clone of this repository.
DIR="$(cd "$(dirname "$0")" && pwd)"
CURL="curlimages/curl:8.11.1@sha256:c1fe1679c34d9784c1b0d1e5f62ac0a79fca01fb6377cdd33e90473c6f9f9a69"
RUN_DIR="$(mktemp -d "${TMPDIR:-/tmp}/validator-verify.XXXXXXXX")"
PREFIX="validator-verify-$(basename "${RUN_DIR}" | tr '[:upper:].' '[:lower:]-')"
NET="${PREFIX}-net"
OWNED=()
BUILT=()
BACKGROUND=()
NETWORK_CREATED=0

cleanup_all() {
  local ec=$?
  # A lane's first use still running in the background stops before its
  # container is removed under it, and a log no await printed (a cancel, a
  # timeout, a foreground failure) is printed before the run directory goes.
  if [ "${#BACKGROUND[@]}" -gt 0 ]; then
    for p in "${BACKGROUND[@]}"; do kill "${p}" >/dev/null 2>&1 || true; done
    wait >/dev/null 2>&1 || true
  fi
  for log in "${RUN_DIR}"/first-use-*.log; do
    [ -e "${log}" ] && [ ! -e "${log%.log}.printed" ] || continue
    echo "--- $(basename "${log}" .log) (interrupted) ---"
    cat "${log}" || true
  done
  if [ "${#OWNED[@]}" -gt 0 ]; then
    if [ "${ec}" -ne 0 ]; then
      for c in "${OWNED[@]}"; do docker logs "${c}" 2>&1 | tail -100 || true; done
    fi
    for c in "${OWNED[@]}"; do docker rm -f "${c}" >/dev/null 2>&1 || true; done
  fi
  if [ "${NETWORK_CREATED}" = 1 ]; then docker network rm "${NET}" >/dev/null 2>&1 || true; fi
  # The images this run built carry its own prefix and are used by nothing
  # after it, so they go with it, by the exact tags it built.
  if [ "${#BUILT[@]}" -gt 0 ]; then docker image rm "${BUILT[@]}" >/dev/null 2>&1 || true; fi
  rm -rf "${RUN_DIR}"
  exit "${ec}"
}
trap cleanup_all EXIT

# The pinned curl helper is pulled once (host egress only; every validator below
# stays offline); a host that already holds the pinned tag runs the proof without
# registry access.
if docker image inspect "${CURL}" >/dev/null 2>&1; then
  echo "using local ${CURL}"
else
  echo "pulling ${CURL} (host egress only; every validator below stays offline)..."
  docker pull "${CURL}" >/dev/null
fi
docker network create --internal "${NET}" >/dev/null
NETWORK_CREATED=1

# assert_effective_heap IMAGE — the image keeps a 1 GiB maximum heap under both memory
# shapes SHN's hosted validators run with: 4 GiB with no heap option, and 8 GiB with
# JAVA_TOOL_OPTIONS=-Xmx1024m. It runs the image's own Java with its own environment,
# so a base that sets a heap option, or a JVM whose ergonomics change, fails here. The
# CPU count changes the collector, not the heap, so the check sets none.
assert_effective_heap() {
  local image="$1" shape mem env got host out="${RUN_DIR}/heap.txt"
  host="$(docker info --format '{{.MemTotal}}')" || {
    echo "FAIL: docker info could not read the Docker host's memory" >&2
    return 1
  }
  # A limit at or above the host's memory is no limit: the JVM sizes from the host.
  if [ "${host:-0}" -le "$((4 * 1024 * 1024 * 1024))" ]; then
    echo "FAIL: the Docker host has ${host:-unknown} bytes of memory; measuring the 4 GiB lane shape needs more than 4 GiB" >&2
    return 1
  fi
  for shape in "4g UNSET=" "8g JAVA_TOOL_OPTIONS=-Xmx1024m"; do
    read -r mem env <<<"${shape}"
    docker run --rm --network none --memory "${mem}" --env "${env}" \
      --entrypoint java "${image}" -XX:+PrintFlagsFinal -version >"${out}" 2>&1 || {
      echo "FAIL: ${image}: java -XX:+PrintFlagsFinal under ${mem} (${env}) did not run:" >&2
      cat "${out}" >&2
      return 1
    }
    got="$(awk '$2 == "MaxHeapSize" {print $4}' "${out}")"
    if [ "${got}" != "1073741824" ]; then
      echo "FAIL: ${image} under ${mem} (${env}): MaxHeapSize=${got:-unread}, want 1073741824 (the lanes' 1 GiB heap)" >&2
      return 1
    fi
  done
  echo "heap OK: ${image} keeps a 1 GiB MaxHeapSize under every lane's memory"
}

# build_line LINE IMAGE — builds the per-line sidecar image (network at BUILD
# time only, for the IG package downloads baked into the image). With
# IG_PACKAGES_DIR set, the build reads the IG packages from that directory (the
# Dockerfile's igpackages build context) before the registry, and with
# IG_PACKAGES_OFFLINE=1 it refuses the registry; either way each package is
# checked against its pinned sha256. With SHN_TOMCAT_JARS_CONTEXT set to
# tomcat-jars=docker-image://<image>@sha256:<digest>, the build reads the Tomcat
# jars from that image instead of Maven Central; either way the backport checks
# each jar against its pinned sha256.
build_line() {
  local line="$1" image="$2" ig=()
  echo "building ${image} (SHN_IG_LINE=${line})..."
  BUILT+=("${image}")
  if [ -n "${IG_PACKAGES_DIR:-}" ]; then
    ig=(--build-context "igpackages=${IG_PACKAGES_DIR}")
  fi
  if [ -n "${SHN_TOMCAT_JARS_CONTEXT:-}" ]; then
    [[ "${SHN_TOMCAT_JARS_CONTEXT}" =~ ^tomcat-jars=docker-image://[^@[:space:]]+@sha256:[0-9a-f]{64}$ ]] ||
      { echo "SHN_TOMCAT_JARS_CONTEXT must be tomcat-jars=docker-image://<image>@sha256:<64 hex>" >&2; exit 2; }
    ig+=(--build-context "${SHN_TOMCAT_JARS_CONTEXT}")
  fi
  docker build --build-arg "SHN_IG_LINE=${line}" --build-arg "IG_PACKAGES_OFFLINE=${IG_PACKAGES_OFFLINE:-}" \
    ${ig[@]+"${ig[@]}"} -t "${image}" "${DIR}"
  local base runtime platform
  # The engine image the WAR comes from, and the runtime base the image runs on (the
  # hapi-runtime stage's FROM): the engine fixes argv, user and workdir; the runtime base
  # fixes the environment it sets, the JRE's own among it.
  base="$(awk '/^FROM hapiproject\/hapi@/{print $2; exit}' "${DIR}/Dockerfile")"
  runtime="$(awk '$1 == "FROM" && $(NF-1) == "AS" && $NF == "hapi-runtime" {print $2; exit}' "${DIR}/Dockerfile")"
  [ -n "${base}" ] && [ -n "${runtime}" ] || { echo "verify: the engine or runtime base is not found in the Dockerfile" >&2; return 1; }
  docker image inspect "${image}" >"${RUN_DIR}/image.json"
  platform="$(python3 -c 'import json,sys; i=json.load(open(sys.argv[1]))[0]; print(i["Os"]+"/"+i["Architecture"]+("/"+i["Variant"] if i.get("Variant") else ""))' "${RUN_DIR}/image.json")"
  # BuildKit may retain FROM only in its build cache. Load the immutable bases
  # into the image store for inspection, matching the built image's platform.
  docker pull --platform "${platform}" "${base}" >/dev/null
  docker image inspect "${base}" >"${RUN_DIR}/base.json"
  docker pull --platform "${platform}" "${runtime}" >/dev/null
  docker image inspect "${runtime}" >"${RUN_DIR}/runtime.json"
  python3 "${DIR}/verify-state.py" image "${RUN_DIR}/base.json" "${RUN_DIR}/runtime.json" "${RUN_DIR}/image.json" "${line}"
  echo "built line=${line} image=${image} id=$(docker image inspect -f '{{.Id}}' "${image}")"
}

# The consumers' $validate client budget: the gateway's validator client gives a
# $validate 30s, and so does the network's own scenario tooling. Every first-call
# timing below must land under it or the readiness signal is not doing its job.
FIRST_VALIDATE_BUDGET_SECS=30

# assert_under_budget LINE WHAT SECS — fails the gate when a fresh lane's first
# $validate for WHAT took SECS >= FIRST_VALIDATE_BUDGET_SECS.
assert_under_budget() {
  local line="$1" what="$2" secs="$3"
  if [ "${secs}" -ge "${FIRST_VALIDATE_BUDGET_SECS}" ]; then
    echo "FAIL: line ${line}: first \$validate of ${what} took ${secs}s on a lane /healthcheck called ready (budget ${FIRST_VALIDATE_BUDGET_SECS}s) — the warm-up did not warm what the lane serves"
    exit 1
  fi
  echo "first \$validate of ${what}: ${secs}s (budget ${FIRST_VALIDATE_BUDGET_SECS}s)"
}

# verify_verdict_window CONTAINER LINE [HEALTH_AT] — run the strict PAS corpus
# immediately after readiness and then at fixed intervals through 100 seconds.
# Each command is an assertion. A failure returns immediately without a retry.
verify_verdict_window() {
  local container="$1" line="$2" health_at="${3:-$SECONDS}"
  local elapsed=0 attempt=1
  while :; do
    echo "strict verdict verification line=${line} attempt=${attempt} minimum_after_health=${elapsed}s actual_after_health=$((SECONDS - health_at))s"
    if ! docker exec "${container}" /healthcheck verify-verdicts --budget 30s; then
      echo "FAIL: line ${line}: strict verdict verification failed on attempt ${attempt}"
      return 1
    fi
    echo "strict verdict verification completed line=${line} attempt=${attempt} actual_after_health=$((SECONDS - health_at))s"
    if [ "${elapsed}" -ge 100 ]; then
      break
    fi
    sleep 5
    elapsed=$((elapsed + 5))
    attempt=$((attempt + 1))
  done
}

# Lanes. The lines are pipelined: line N+1 boots while line
# N runs its verdict window, so at most two lanes run at once. A lane's first
# use (readiness, then the verdict window from the moment it is healthy) runs
# as soon as that lane is up, as a background job with its own log; its closing
# checks run in the foreground once the lane before it has finished. Every
# per-lane file carries the line, so the two lanes never share one.

# probe runs a curl helper ON the isolated network (the validator publishes no host port).
probe() { docker run --rm --network "${NET}" -v "${DIR}/testdata:/golden:ro" "${CURL}" --connect-timeout 4 --max-time 30 "$@"; }

# start_line LINE IMAGE CONTAINER — creates and starts IMAGE on the isolated
# network in this shell (so the EXIT trap owns it), and starts its boot clock.
start_line() {
  local line="$1" image="$2" container="$3"
  local arch
  arch="$(docker image inspect -f '{{.Architecture}}' "${image}")"
  (cd "${DIR}" && GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH="${arch}" go build -trimpath -o "${RUN_DIR}/runtime-probe-${line}" ./testdata/process-child)
  chmod 755 "${RUN_DIR}" "${RUN_DIR}/runtime-probe-${line}"
  PYTHONDONTWRITEBYTECODE=1 python3 "${DIR}/test_verify_admission.py"
  local create_args=(--name "${container}" --network "${NET}" -v "${RUN_DIR}/runtime-probe-${line}:/runtime-probe:ro")
  if [ "${line}" = 2.1 ]; then
    # A real Spring file-source conflict must lose to the owned CLI suffix.
    # This is explicit verifier configuration, not a measured production sample.
    printf 'server.port=19090\nserver.address=0.0.0.0\n' >"${RUN_DIR}/binding-conflict.properties"
    chmod 644 "${RUN_DIR}/binding-conflict.properties"
    create_args+=(-v "${RUN_DIR}/binding-conflict.properties:/binding-conflict.properties:ro" -e SPRING_CONFIG_ADDITIONAL_LOCATION=file:/binding-conflict.properties)
  fi
  echo "${SECONDS}" >"${RUN_DIR}/boot-${line}"
  docker create "${create_args[@]}" "${image}" >/dev/null
  OWNED+=("${container}")
  docker start "${container}" >/dev/null
}

# first_use LINE CONTAINER — readiness inside the startup budget, the earliest
# admission samples, then the strict verdict window from the moment the lane is
# healthy. It marks the window's start (window-LINE), which is when the next
# lane may boot.
first_use() {
  local line="$1" container="$2"
  local base="http://${container}:8080/fhir"
  local boot
  boot="$(cat "${RUN_DIR}/boot-${line}")"

  echo "waiting for ${container} readiness (line ${line}; ISOLATED; PID-1 warm-up budget 600s)..."
  local ready=0
  while [ "$((SECONDS - boot))" -lt 600 ]; do
    if docker exec "${container}" /healthcheck >/dev/null 2>&1; then ready=1; break; fi
    if [ "$(docker inspect -f '{{.State.Running}}' "${container}")" != true ]; then break; fi
    sleep 1
  done
  if [ "${ready}" != 1 ] || [ "$((SECONDS - boot))" -ge 600 ]; then
    echo "FAIL: line ${line}: no readiness inside startup budget"
    docker exec "${container}" /healthcheck || true
    exit 1
  fi
  local health_at=${SECONDS}
  echo "start-to-ready line=${line} elapsed=$((SECONDS - boot))s"
  docker exec "${container}" /runtime-probe observe-runtime >"${RUN_DIR}/runtime-${line}.json"
  python3 "${DIR}/verify_admission.py" <"${RUN_DIR}/runtime-${line}.json"
  cat "${RUN_DIR}/runtime-${line}.json"
  # A same-network peer can reach public 8080 but cannot bypass admission at 18080.
  local private_status
  # One curl process in one peer container proves public reachability first;
  # --fail-early prevents an earlier DNS/HTTP failure being hidden by the next URL.
  if probe --fail-early -fsS "${base}/metadata" --next --connect-timeout 4 --max-time 30 -sS -v "http://${container}:18080/fhir/metadata" >"${RUN_DIR}/peer-public-${line}.json" 2>"${RUN_DIR}/private-${line}.stderr"; then
    private_status=0
  else
    private_status=$?
  fi
  # This earliest ordinary sample precedes all verifier cache seeding and must
  # retain the historical localhost worker authority throughout its full JSON.
  python3 "${DIR}/verify_admission.py" peer "${private_status}" "${RUN_DIR}/private-${line}.stderr" "${RUN_DIR}/peer-public-${line}.json"
  : >"${RUN_DIR}/window-${line}"
  verify_verdict_window "${container}" "${line}" "${health_at}"
}

# closing_checks LINE CONTAINER — everything after the window: the warm-up and
# composition records, the consumers' first-call budget, the resolution
# witnesses, the admission samples and the logs; then the lane is removed.
closing_checks() {
  local line="$1" container="$2"
  local base="http://${container}:8080/fhir"
  docker cp "${container}:/tmp/shn-validator-warm" "${RUN_DIR}/warm-${line}.json"
  python3 "${DIR}/verify-state.py" ready "${line}" <"${RUN_DIR}/warm-${line}.json"
  docker logs "${container}" >"${RUN_DIR}/warm-before-${line}.log" 2>&1
  python3 "${DIR}/verify-state.py" logs "${line}" <"${RUN_DIR}/warm-before-${line}.log"
  # The composition's cold cost is a declared number: the package cache indexes
  # exactly the StructureDefinitions the manifest declares for this line
  # (indexed-counts.json, generated from the network's IG manifest). A
  # different count is a composition change that must re-measure and re-declare.
  local indexed declared
  indexed=$(grep -c 'Indexing StructureDefinition' "${RUN_DIR}/warm-before-${line}.log" || true)
  declared=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["lines"][sys.argv[2]])' "${DIR}/indexed-counts.json" "${line}")
  if [ "${indexed}" != "${declared}" ]; then
    echo "FAIL: line ${line}: the lane indexed ${indexed} StructureDefinitions at boot, the manifest declares ${declared} — a composition change re-measures and re-declares its cold cost (the network's IG manifest, lines.${line}.indexedStructureDefinitions)"
    exit 1
  fi
  echo "indexed StructureDefinitions line=${line} count=${indexed} (declared ${declared})"
  for _ in $(seq 1 6); do docker exec "${container}" /healthcheck; done
  echo "OK: line ${line} observer ready and supervisor marker persisted"

  # (golden | resourceType | Da Vinci canonical) — these canonicals must resolve
  # against this line's baked IGs; the check is profile RESOLUTION, not a bare
  # 200. The PAS/DTR entries use that line's own vendored golden (testdata/<line>/
  # for 2.1/2.2; the top-level testdata/ pair for 2.0, unchanged); the CDex
  # entry is line-neutral (a single native line) and always the top-level copy.
  local pas_dtr_dir="."
  if [ "${line}" = "2.1" ] || [ "${line}" = "2.2" ]; then
    pas_dtr_dir="${line}"
  fi
  local probes=(
    "${pas_dtr_dir}/claim-bundle.json|Bundle|http://hl7.org/fhir/us/davinci-pas/StructureDefinition/profile-pas-request-bundle"
    "${pas_dtr_dir}/questionnaireresponse-autofill.json|QuestionnaireResponse|http://hl7.org/fhir/us/davinci-dtr/StructureDefinition/dtr-questionnaireresponse"
    "cdex-task-data-request.json|Task|http://hl7.org/fhir/us/davinci-cdex/StructureDefinition/cdex-task-data-request"
  )
  for p in "${probes[@]}"; do
    IFS='|' read -r file rt canon <<<"${p}"
    local t0 t1
    t0=$(date +%s)
    probe -sS --fail-with-body -X POST "${base}/${rt}/\$validate?profile=${canon}" \
      -H 'Content-Type: application/fhir+json' --data-binary "@/golden/${file}" \
    | python3 "${DIR}/verify-profile.py" "${canon}"
    t1=$(date +%s)
    assert_under_budget "${line}" "${rt} (${canon})" "$((t1 - t0))"
  done

  # The consumer-facing property: a profile the warm-up never touched (US Core
  # Patient — in every line's package set, in no warm-up row) still answers inside
  # the budget on a fresh lane, because the engine init the warm-up paid for is the
  # ~40s of the cold cost; a single profile's snapshot is seconds. A bare Patient is
  # enough: the assertion is the latency and that an OperationOutcome came back,
  # not the verdict.
  local t0 t1
  t0=$(date +%s)
  probe -s -X POST "${base}/Patient/\$validate?profile=http://hl7.org/fhir/us/core/StructureDefinition/us-core-patient" \
    -H 'Content-Type: application/fhir+json' --data '{"resourceType":"Patient"}' \
  | python3 -c '
import json,sys
oo=json.load(sys.stdin)
if oo.get("resourceType")!="OperationOutcome": sys.exit("FAIL: non-OperationOutcome for the cold-profile Patient validate call")
print("OK: cold-profile Patient validate call answered")
'
  t1=$(date +%s)
  assert_under_budget "${line}" "Patient (us-core-patient, never warmed)" "$((t1 - t0))"

  # Exact-version and core-first witnesses of the engine's resolution rules: the
  # lane's own us-core-patient version validates; the other line's version is
  # refused as an unknown profile (the package cache has no version fallback);
  # a core canonical pinned to a version nothing carries still validates (core
  # is version-blind for hl7.org canonicals). The lane's US Core version is
  # read from the container's own configuration, never spelled here.
  local uscore other
  uscore=$(docker inspect "${container}" --format '{{range .Config.Env}}{{println .}}{{end}}' | awk -F= -v k="hapi.fhir.implementationguides.uscore.version" '$1==k{print substr($0, length(k)+2)}')
  [ -n "${uscore}" ] || { echo "FAIL: line ${line}: could not read the lane's US Core version from its own env"; exit 1; }
  if [ "${uscore}" = "6.1.0" ]; then other=7.0.0; else other=6.1.0; fi
  witness() { # LABEL MODE RESOURCE_TYPE BODY
    probe -s -X POST "${base}/$3/\$validate" -H 'Content-Type: application/fhir+json' --data "$4" \
      | python3 "${DIR}/verify-witness.py" "$2" "$1"
  }
  local patient='{"resourceType":"Patient","id":"w","identifier":[{"system":"urn:shn:probe","value":"w"}],"name":[{"family":"Witness","given":["W"]}],"gender":"female"'
  witness "line ${line} us-core-patient|${uscore} (the lane's version)" clean Patient "${patient},\"meta\":{\"profile\":[\"http://hl7.org/fhir/us/core/StructureDefinition/us-core-patient|${uscore}\"]}}"
  witness "line ${line} us-core-patient|${other} (another line's version)" unknown-profile Patient "${patient},\"meta\":{\"profile\":[\"http://hl7.org/fhir/us/core/StructureDefinition/us-core-patient|${other}\"]}}"
  witness "line ${line} Patient|9.9.9 (core canonical, version-blind)" clean Patient "${patient},\"meta\":{\"profile\":[\"http://hl7.org/fhir/StructureDefinition/Patient|9.9.9\"]}}"
  # The copied R5 Encounter profile (the support package's derived closure) pins
  # alternate-reference on two of its Reference elements at 5.2.0, a version no
  # lane loads; the loaded definition is 5.3.0-ballot-tc1 (the support package's
  # copy on 2.0/2.1, the extensions package on 2.2). The engine's versioned-url
  # fallback resolves the core-namespace canonical to the loaded definition: an
  # Encounter declaring profile-Encounter with that slice populated is NOT
  # refused, and a string in the Reference's place is rejected — both halves
  # witnessed here, so the tolerance reason in the manifest describes what the
  # engine does.
  local encounter='{"resourceType":"Encounter","id":"w","meta":{"profile":["http://hl7.org/fhir/5.0/StructureDefinition/profile-Encounter"]},"status":"finished","class":{"system":"http://terminology.hl7.org/CodeSystem/v3-ActCode","code":"AMB"},"basedOn":[{"reference":"ServiceRequest/w","extension":[{"url":"http://hl7.org/fhir/StructureDefinition/alternate-reference",'
  witness "line ${line} profile-Encounter with alternate-reference populated (not refused)" clean Encounter "${encounter}\"valueReference\":{\"reference\":\"CarePlan/w\"}}]}]}"
  witness "line ${line} profile-Encounter with alternate-reference mistyped (validated against the loaded definition)" type-refused Encounter "${encounter}\"valueString\":\"not-a-reference\"}]}]}"
  if [ "${line}" = "2.2" ]; then
    # DTR 2.2.0 pins version-specific extension canonicals (|5.3.0-ballot-tc1);
    # the golden that uses them must validate clean, not merely resolve its profile.
    probe -sS --fail-with-body -X POST "${base}/QuestionnaireResponse/\$validate?profile=http://hl7.org/fhir/us/davinci-dtr/StructureDefinition/dtr-questionnaireresponse" \
      -H 'Content-Type: application/fhir+json' --data-binary "@/golden/2.2/questionnaireresponse-autofill.json" \
      | python3 "${DIR}/verify-witness.py" clean "line 2.2 DTR QuestionnaireResponse golden with |5.3.0-ballot-tc1 references"
  fi
  # The HAPI starter's MCP server is off (ENV SPRING_AI_MCP_SERVER_ENABLED=false in each
  # line's stage): its endpoint answers 404 like any unmapped path, where a running MCP
  # servlet answers a GET with 400.
  local mcp
  mcp="$(probe -s -o /dev/null -w '%{http_code}' -H 'Accept: text/event-stream, application/json' "http://${container}:8080/mcp/messages")"
  if [ "${mcp}" != 404 ]; then
    echo "FAIL: ${line}: /mcp/messages answered ${mcp}, want 404 (the MCP server must be off)" >&2
    exit 1
  fi
  echo "OK: ${line}: MCP server off (/mcp/messages answers 404)"

  # Ordinary metadata is globally cached by HAPI. Preserve this late sample
  # before any no-cache probe can replace the worker/observer's cached statement.
  probe -fsS -H 'Host: original.example:18089' "${base}/metadata" >"${RUN_DIR}/metadata-host-${line}.json"
  python3 "${DIR}/verify_admission.py" metadata "${RUN_DIR}/metadata-host-${line}.json"
  # Fresh derivation must reflect each distinct incoming authority exactly.
  probe -fsS -H 'Cache-Control: no-cache' -H 'Host: original.example:18089' "${base}/metadata" >"${RUN_DIR}/metadata-fresh-a-${line}.json"
  python3 "${DIR}/verify_admission.py" metadata "${RUN_DIR}/metadata-fresh-a-${line}.json" 'http://original.example:18089/fhir'
  probe -fsS -H 'Cache-Control: no-cache' -H 'Host: alternate.example:18090' "${base}/metadata" >"${RUN_DIR}/metadata-fresh-b-${line}.json"
  python3 "${DIR}/verify_admission.py" metadata "${RUN_DIR}/metadata-fresh-b-${line}.json" 'http://alternate.example:18090/fhir'
  # Both sides bypass cached metadata, so equality witnesses Java's actual
  # forwarded-header derivation without adding any header policy to forwarding.
  probe -fsS -H 'Cache-Control: no-cache' -H 'Host: original.example:18089' -H 'X-Forwarded-Host: forwarded.example:18443' -H 'X-Forwarded-Proto: https' "${base}/metadata" >"${RUN_DIR}/metadata-forwarded-${line}.json"
  docker run --rm --network "container:${container}" "${CURL}" --connect-timeout 4 --max-time 30 -fsS -H 'Cache-Control: no-cache' -H 'Host: original.example:18089' -H 'X-Forwarded-Host: forwarded.example:18443' -H 'X-Forwarded-Proto: https' 'http://127.0.0.1:18080/fhir/metadata' >"${RUN_DIR}/metadata-private-${line}.json"
  python3 "${DIR}/verify_admission.py" forwarded "${RUN_DIR}/metadata-forwarded-${line}.json" "${RUN_DIR}/metadata-private-${line}.json"
  probe -fsS -D - -H 'Host: original.example:18089' -H 'Content-Type: application/fhir+json' --data-binary '{"resourceType":"Patient"}' "${base}/Patient" >"${RUN_DIR}/location-${line}.response"
  python3 "${DIR}/verify_admission.py" location "${RUN_DIR}/location-${line}.response"
  echo "actual public Host/base, forwarded-header equivalence, Location and peer isolation verified line=${line}"
  docker logs "${container}" >"${RUN_DIR}/warm-after-${line}.log" 2>&1
  python3 "${DIR}/verify-state.py" logs "${line}" <"${RUN_DIR}/warm-after-${line}.log"
  # Every "Found multiple package versions" HAPI logged must name a canonical the
  # closure inventory already records as carried by two loaded packages
  # (known-collisions.json, generated from the network's IG closure inventory for the line);
  # anything else is the nondeterministic resolution the closure gate excludes.
  python3 "${DIR}/verify-collisions.py" "${line}" <"${RUN_DIR}/warm-after-${line}.log"
  if grep -Ei 'HikariPool.*(timeout|timed out|exhaust)|OutOfMemoryError|Java heap space' "${RUN_DIR}/warm-after-${line}.log"; then
    echo "FAIL: line ${line}: pool or heap exhaustion"; exit 1
  fi
  echo "line ${line}: VALIDATOR OFFLINE VERIFY OK"
  docker rm -f "${container}" >/dev/null 2>&1 || true
}

# first_use_in_background LINE CONTAINER — runs first_use as a background job
# logging to first-use-LINE.log, and records its pid in LANE_PID.
first_use_in_background() {
  local line="$1" container="$2"
  (first_use "${line}" "${container}") >"${RUN_DIR}/first-use-${line}.log" 2>&1 &
  LANE_PID=$!
  BACKGROUND+=("${LANE_PID}")
}

# await_window_start LINE PID — returns once line LINE's verdict window has
# started, or its first use has ended (a failure await_first_use reports).
await_window_start() {
  local line="$1" pid="$2"
  while [ ! -e "${RUN_DIR}/window-${line}" ] && kill -0 "${pid}" 2>/dev/null; do sleep 1; done
}

# await_first_use LINE PID — waits for line LINE's first use, prints its log,
# and fails the gate with its exit status if it failed.
await_first_use() {
  local line="$1" pid="$2" ec=0 kept=() p
  wait "${pid}" || ec=$?
  # A reaped pid leaves the EXIT trap's list: it may be reused.
  for p in "${BACKGROUND[@]}"; do [ "${p}" = "${pid}" ] || kept+=("${p}"); done
  BACKGROUND=("${kept[@]+"${kept[@]}"}")
  cat "${RUN_DIR}/first-use-${line}.log"
  : >"${RUN_DIR}/first-use-${line}.printed"
  if [ "${ec}" -ne 0 ]; then
    echo "FAIL: line ${line}: readiness or the strict verdict window failed (exit ${ec})"
    exit "${ec}"
  fi
}

# run_lanes LINE... — the pipeline. Line N+1 starts once line N's verdict
# window has started; line N's closing checks run once its first use has
# passed, and before line N+2 starts, so at most two lanes run at once.
run_lanes() {
  local lines=("$@") pids=() i line next
  start_line "${lines[0]}" "${PREFIX}:${lines[0]}" "${PREFIX}-${lines[0]}"
  first_use_in_background "${lines[0]}" "${PREFIX}-${lines[0]}"
  pids+=("${LANE_PID}")
  for i in "${!lines[@]}"; do
    line="${lines[$i]}"
    await_window_start "${line}" "${pids[$i]}"
    # A lane that ended before its window failed: report it before booting another.
    if [ "$((i + 1))" -lt "${#lines[@]}" ] && [ -e "${RUN_DIR}/window-${line}" ]; then
      next="${lines[$((i + 1))]}"
      start_line "${next}" "${PREFIX}:${next}" "${PREFIX}-${next}"
      first_use_in_background "${next}" "${PREFIX}-${next}"
      pids+=("${LANE_PID}")
    fi
    await_first_use "${line}" "${pids[$i]}"
    closing_checks "${line}" "${PREFIX}-${line}"
  done
}

# Every image is built first (the 2.1 and 2.2 builds reuse 2.0's layers, so they
# take seconds), then the lanes run pipelined.
# 2.0: unchanged default — build + probe, same bar as before the matrix.
build_line 2.0 "${PREFIX}:2.0"
assert_effective_heap "${PREFIX}:2.0"
bash "${DIR}/verify-process.sh" "${PREFIX}:2.0"
# 2.1: build asserted (proves the line's package set is baked correctly); probe
# SKIPPED by default to keep this gate's wall-time bounded (three
# offline-IG-indexing boots is the expensive part, not the build). Set
# SHN_VALIDATOR_VERIFY_PROBE_2_1=1 to also probe it locally.
build_line 2.1 "${PREFIX}:2.1"
assert_effective_heap "${PREFIX}:2.1"
# 2.2: the RI-facing line — build + probe, same bar as 2.0.
build_line 2.2 "${PREFIX}:2.2"
assert_effective_heap "${PREFIX}:2.2"

LINES=(2.0)
if [ "${SHN_VALIDATOR_VERIFY_PROBE_2_1:-0}" = "1" ]; then
  LINES+=(2.1)
else
  echo "line 2.1: build OK, probe SKIPPED (set SHN_VALIDATOR_VERIFY_PROBE_2_1=1 to probe locally)"
fi
LINES+=(2.2)

run_lanes "${LINES[@]}"

echo "VALIDATOR MATRIX OFFLINE VERIFY OK (2.0 + 2.2 probed; probe_2_1=${SHN_VALIDATOR_VERIFY_PROBE_2_1:-0}; strict_verdicts_through=100s; images ${PREFIX}:2.0|2.1|2.2 removed on exit)"
