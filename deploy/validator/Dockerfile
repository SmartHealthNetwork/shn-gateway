# FR-G3 config-only validator sidecar: the digest-pinned hapiproject/hapi engine's WAR
# (backported) on the pinned distroless Java base, + all seven FHIR IGs baked
# OFFLINE (downloaded at build time, loaded at runtime from file://, no registry
# egress at boot). The HAPI engine is the same digest-pinned one the network's
# conformance testing runs, so what is tested is what partners deploy.
# Single-tenant $validate only — NOT a SoR (no URL_BASED partitioning).
#
# ARG SHN_IG_LINE selects which contract line's IG set is baked: "2.0" (default —
# CMS-0057-F-aligned, unchanged from before the contract-version matrix), "2.1",
# or "2.2". Each line is its own pair of named build
# stages (igs-<line> downloads that line's packages; hapi-<line> bakes + configures
# them) so every line's package versions are literal, manifest-verified text —
# never a shell-substituted version string (a mislabeled hapi.fhir.implementation-
# guides.*.version would let the container silently vouch for the WRONG package,
# exactly the failure mode a live two-version IG experiment documented).
# `docker build --build-arg SHN_IG_LINE=2.2 ...` selects
# the 2.2 image; the final `FROM hapi-${SHN_IG_LINE}` picks the matching stage.
ARG SHN_IG_LINE=2.0

# Stage: distroless-safe healthcheck binary (HAPI base has no shell/curl). Readiness
# is "can validate": PID 1 owns one sequential warm-up worker and withholds public
# forwarding until it succeeds on Java's private loopback endpoint. Ordinary probes
# only observe public metadata and the marker. SHN_IG_LINE selects embedded fixtures.
FROM hapiproject/hapi@sha256:08afec00897a5813b165ff2e8b03ca075986493518bd7a279b9f7c0b89de152f AS backport-engine
# The Tomcat 11.0.25 jars the backport puts in place of the WAR's 11.0.22 ones. By default
# they are fetched from Maven Central, each against its pinned sha256. SHN's own builds pass the
# published copy as the tomcat-jars build context instead (`--build-context
# tomcat-jars=docker-image://<image>@sha256:<digest>`, compose
# `additional_contexts`), so they reach no third party. BuildBackport checks each jar
# against the same pin in either case.
FROM scratch AS tomcat-jars
ADD --checksum=sha256:282b65b9fe43647b1459c0df11101f8599a58de5832075acff485c3705ba4894 https://repo1.maven.org/maven2/org/apache/tomcat/embed/tomcat-embed-core/11.0.25/tomcat-embed-core-11.0.25.jar /
ADD --checksum=sha256:5f84c660ff9a8f85b1c28e1ebe75bb2df486f2457d00257c823888a2e964a793 https://repo1.maven.org/maven2/org/apache/tomcat/embed/tomcat-embed-el/11.0.25/tomcat-embed-el-11.0.25.jar /
ADD --checksum=sha256:7d05c8cac38f39e2e0ac6e6d7d0920823372b3f9dc4fac53aaea96727107601a https://repo1.maven.org/maven2/org/apache/tomcat/embed/tomcat-embed-websocket/11.0.25/tomcat-embed-websocket-11.0.25.jar /

FROM eclipse-temurin:21.0.13.1_2-jdk-jammy@sha256:d8f38a1b0dd10ea48bfdd161614157d29ef6154ca86371446dcd54cadcda8faf AS backport
ARG TARGETPLATFORM
COPY --from=backport-engine /app/main.war /input/main.war
COPY backport /src
COPY --from=tomcat-jars /tomcat-embed-core-11.0.25.jar /tomcat-embed-el-11.0.25.jar /tomcat-embed-websocket-11.0.25.jar /src/tomcat/
RUN --network=none case "$TARGETPLATFORM" in \
      linux/arm64) source_child=sha256:7462b2c2a0576f4b5fd55848b61b00635bfefa1fd5cfdd787cab5f8f1aea8a43; compiler_child=sha256:44a2a331382456047c7a13f948847fb434b6b00ac03f4dceb28362fa386855df ;; \
      linux/amd64) source_child=sha256:ae7c5abd7b6c6c34af4142ba28b2ccf47509a2de62447a513a5561d88d41fa69; compiler_child=sha256:7b175f5978be1490586b15feee7e1ae02bf683435ff0d5ecad2f0449938ea604 ;; \
      *) exit 2 ;; \
    esac && /src/build.sh /input/main.war /out "$TARGETPLATFORM" "$source_child" "$compiler_child"

FROM golang:1.26.11-alpine@sha256:ae52b5bc6ed045a9ed26ab03dc19327a802a9cc9aa8b27ed57f5c6b60579b0bb AS hc
WORKDIR /src
COPY go.mod *.go ./
COPY testdata ./testdata
# internal/ holds the recording replay helper the tests import.
COPY internal ./internal
# The image build vets the module's tests (go vet compiles them) but does not
# run them: a loaded build runner flaked their timing. Run them with
# `GOWORK=off go test ./...` in this directory.
RUN go vet ./... && CGO_ENABLED=0 go build -o /healthcheck .

# The IG packages a build may pass as the igpackages build context
# (`--build-context igpackages=<dir>`, compose `additional_contexts`): a
# directory of <name>-<version>.tgz archives. Empty by default, so every
# package below is downloaded from the registry. Each package, from either
# source, is checked against its pinned sha256 before the image uses it, and
# IG_PACKAGES_OFFLINE=1 refuses the registry: a package the context does not
# hold then fails the build.
FROM scratch AS igpackages

# Stage: the 2.0-line IG packages, from the igpackages context or the registry (network at BUILD time only).
FROM alpine:3 AS igs-2.0
ARG IG_PACKAGES_OFFLINE=
RUN [ "$IG_PACKAGES_OFFLINE" = 1 ] || apk add --no-cache curl
COPY --from=igpackages / /igcache/
WORKDIR /packages
RUN igfetch() { if [ -f "/igcache/$1" ]; then cp "/igcache/$1" "$1"; elif [ "$IG_PACKAGES_OFFLINE" = 1 ]; then echo "igfetch: $1 is not in the igpackages build context, and IG_PACKAGES_OFFLINE=1 refuses the registry" >&2; return 1; else curl --retry 5 --retry-delay 5 --retry-all-errors -fLSso "$1" "$2"; fi; } \
 && igfetch hl7.fhir.us.core-6.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.core/6.1.0 \
 && echo "ec096f29bc4ce8f04117dfc4ef82e7289c67a7e2188892e86288c45389d158d9  hl7.fhir.us.core-6.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-crd-2.0.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-crd/2.0.1 \
 && echo "977ac1841346de0d9b50896dddd4834175ab41c6e25a58ca12e266f95a1c17fe  hl7.fhir.us.davinci-crd-2.0.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-dtr-2.0.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-dtr/2.0.1 \
 && echo "a2840c31da3277d7b78c74baf65bcbeee97ddfe4f956810bffd79d9cfe5c64f0  hl7.fhir.us.davinci-dtr-2.0.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-pas-2.0.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-pas/2.0.1 \
 && echo "1ba4159f2a1ea000dfb1685601bfc902c603a1c59ce2127118ee0a7aec694218  hl7.fhir.us.davinci-pas-2.0.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.uv.sdc-3.0.0.tgz https://packages.simplifier.net/hl7.fhir.uv.sdc/3.0.0 \
 && echo "be5c3f0a7f82e072b40739e05fb68f3e58e44c9bd040cd901b1b55c62f23dca2  hl7.fhir.uv.sdc-3.0.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-cdex-2.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-cdex/2.1.0 \
 && echo "7c950274d8128934868254e1a620dd44d63d9f62bed36edaa70018b70cd1102d  hl7.fhir.us.davinci-cdex-2.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-hrex-1.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-hrex/1.1.0 \
 && echo "a122c031bc7d285a7aff18e18462728e499043e47f3675f43d4b359884287359  hl7.fhir.us.davinci-hrex-1.1.0.tgz" | sha256sum -c
# shn.fhir.carry is SHN-authored and not published to a public registry, so it
# cannot be fetched like the packages above. It is a COMMITTED build input in
# this context (shnig/, see that directory's README.md): pinned to 1.0.0,
# byte-reproducible from source, and drift-checked against a fresh build.
# Committed rather than staged at build time so this context — which the
# published deploy/bundle/ install unit builds directly — is self-sufficient.
COPY shnig/shn.fhir.carry-1.0.0.tgz /packages/shn.fhir.carry-1.0.0.tgz
COPY support/shn.fhir.validation-support-1.5.0.tgz /packages/shn.fhir.validation-support-1.5.0.tgz

# Stage: the 2.1-line IG packages, from the igpackages context or the registry (network at BUILD time only).
FROM alpine:3 AS igs-2.1
ARG IG_PACKAGES_OFFLINE=
RUN [ "$IG_PACKAGES_OFFLINE" = 1 ] || apk add --no-cache curl
COPY --from=igpackages / /igcache/
WORKDIR /packages
RUN igfetch() { if [ -f "/igcache/$1" ]; then cp "/igcache/$1" "$1"; elif [ "$IG_PACKAGES_OFFLINE" = 1 ]; then echo "igfetch: $1 is not in the igpackages build context, and IG_PACKAGES_OFFLINE=1 refuses the registry" >&2; return 1; else curl --retry 5 --retry-delay 5 --retry-all-errors -fLSso "$1" "$2"; fi; } \
 && igfetch hl7.fhir.us.core-7.0.0.tgz https://packages.simplifier.net/hl7.fhir.us.core/7.0.0 \
 && echo "f47243e558b0a91104a2f80d4269d974d89862227e62ca2068f5bc4cba625737  hl7.fhir.us.core-7.0.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-crd-2.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-crd/2.1.0 \
 && echo "7f77431ec5b2bf9f0569a790c170f68104be208f8167b1368deb0d58a5ab82c4  hl7.fhir.us.davinci-crd-2.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-dtr-2.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-dtr/2.1.0 \
 && echo "4e6e1b3c26b41d75433cb3c16345272b59ec40d00667245d07610b74779df640  hl7.fhir.us.davinci-dtr-2.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-pas-2.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-pas/2.1.0 \
 && echo "a0daef9c5acf6954c15ebd713477ce49962e56c0c2ac4362d1381aee8f7892df  hl7.fhir.us.davinci-pas-2.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.uv.sdc-3.0.0.tgz https://packages.simplifier.net/hl7.fhir.uv.sdc/3.0.0 \
 && echo "be5c3f0a7f82e072b40739e05fb68f3e58e44c9bd040cd901b1b55c62f23dca2  hl7.fhir.uv.sdc-3.0.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-cdex-2.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-cdex/2.1.0 \
 && echo "7c950274d8128934868254e1a620dd44d63d9f62bed36edaa70018b70cd1102d  hl7.fhir.us.davinci-cdex-2.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-hrex-1.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-hrex/1.1.0 \
 && echo "a122c031bc7d285a7aff18e18462728e499043e47f3675f43d4b359884287359  hl7.fhir.us.davinci-hrex-1.1.0.tgz" | sha256sum -c
COPY shnig/shn.fhir.carry-1.0.0.tgz /packages/shn.fhir.carry-1.0.0.tgz
COPY support/shn.fhir.validation-support-1.5.0.tgz /packages/shn.fhir.validation-support-1.5.0.tgz

# Stage: the 2.2-line IG packages, from the igpackages context or the registry (network at BUILD time only).
FROM alpine:3 AS igs-2.2
ARG IG_PACKAGES_OFFLINE=
RUN [ "$IG_PACKAGES_OFFLINE" = 1 ] || apk add --no-cache curl
COPY --from=igpackages / /igcache/
WORKDIR /packages
RUN igfetch() { if [ -f "/igcache/$1" ]; then cp "/igcache/$1" "$1"; elif [ "$IG_PACKAGES_OFFLINE" = 1 ]; then echo "igfetch: $1 is not in the igpackages build context, and IG_PACKAGES_OFFLINE=1 refuses the registry" >&2; return 1; else curl --retry 5 --retry-delay 5 --retry-all-errors -fLSso "$1" "$2"; fi; } \
 && igfetch hl7.fhir.us.core-7.0.0.tgz https://packages.simplifier.net/hl7.fhir.us.core/7.0.0 \
 && echo "f47243e558b0a91104a2f80d4269d974d89862227e62ca2068f5bc4cba625737  hl7.fhir.us.core-7.0.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-crd-2.2.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-crd/2.2.1 \
 && echo "9ce47b6a53f7c138a5c5952ddea2fbdaf282c346aae1d3a3947664e3e5e16525  hl7.fhir.us.davinci-crd-2.2.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-dtr-2.2.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-dtr/2.2.0 \
 && echo "027894027a86e3a250252ac61476f82ca509a2ed04dbd4bad0816d2e24f204ea  hl7.fhir.us.davinci-dtr-2.2.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-pas-2.2.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-pas/2.2.1 \
 && echo "da2aac8e480ce66fe27812af18e3c9bc190b08a33d5d7e1c850caf9097fb210e  hl7.fhir.us.davinci-pas-2.2.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.uv.sdc-4.0.0.tgz https://packages.simplifier.net/hl7.fhir.uv.sdc/4.0.0 \
 && echo "d785be8474c7ec7988e32e326430d9ca4aeb2cac4a1f195022e4d6f7dc5c5291  hl7.fhir.uv.sdc-4.0.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-cdex-2.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-cdex/2.1.0 \
 && echo "7c950274d8128934868254e1a620dd44d63d9f62bed36edaa70018b70cd1102d  hl7.fhir.us.davinci-cdex-2.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-hrex-1.2.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-hrex/1.2.0 \
 && echo "f28749c04bed6c791aa8aa594dbaffcdbabd4605d650860389dc2c2c61173c44  hl7.fhir.us.davinci-hrex-1.2.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.uv.extensions.r4-5.3.0-ballot-tc1.tgz https://packages.simplifier.net/hl7.fhir.uv.extensions.r4/5.3.0-ballot-tc1 \
 && echo "5f5d1e88052d615453e6b7a1eb4f885df36590f14b52974e5860485d16819bd9  hl7.fhir.uv.extensions.r4-5.3.0-ballot-tc1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.uv.cpg-1.0.0.tgz https://packages.simplifier.net/hl7.fhir.uv.cpg/1.0.0 \
 && echo "ef5aa60d6d5a6537db0365a4e2ee6dca008b7d56057ce96b0f07c4a7a6f28311  hl7.fhir.uv.cpg-1.0.0.tgz" | sha256sum -c
COPY shnig/shn.fhir.carry-1.0.0.tgz /packages/shn.fhir.carry-1.0.0.tgz
COPY support/shn.fhir.validation-support-1.5.0.tgz /packages/shn.fhir.validation-support-1.5.0.tgz

# The runtime base's JVM trust store without the four eMudhra emSign roots
# (CVE-2026-114820): the JRE reads lib/security/cacerts through links to
# /etc/ssl/certs/java/cacerts, and the runtime stage copies this edited store
# over it. The store comes from the same pinned base as the runtime stage.
FROM eclipse-temurin:21.0.13.1_2-jdk-jammy@sha256:d8f38a1b0dd10ea48bfdd161614157d29ef6154ca86371446dcd54cadcda8faf AS truststore
COPY --from=gcr.io/distroless/java21-debian13:nonroot@sha256:128bd878463537eef7771b50fecf68faace9089f654a2d233f1c4f344e6817d9 /etc/ssl/certs/java/cacerts /in/cacerts
COPY truststore/drop-emsign-roots.sh /truststore/drop-emsign-roots.sh
RUN --network=none bash /truststore/drop-emsign-roots.sh /in/cacerts /out/cacerts

# Stage: the runtime every lane runs on — the pinned distroless Java 21 base, a later
# build of the one upstream builds hapiproject/hapi on: the same environment apart from
# the JRE's version (newer here), which may differ only within the same feature release;
# verify.sh checks that against the engine image. Upstream's bundled extras are left out
# (an unused OpenTelemetry agent jar carries a CRITICAL advisory). Distroless defaults
# differ from upstream's, so the user and directory are restated here once.
FROM gcr.io/distroless/java21-debian13:nonroot@sha256:128bd878463537eef7771b50fecf68faace9089f654a2d233f1c4f344e6817d9 AS hapi-runtime
USER 65532:65532
COPY --from=truststore /out/cacerts /etc/ssl/certs/java/cacerts
WORKDIR /app

# Stage: 2.0-line HAPI validator with its IGs baked + loaded from file:// (offline at runtime).
FROM hapi-runtime AS hapi-2.0
# The HAPI starter serves an MCP server by default (/mcp/messages, /sse), a second way into
# the FHIR server that nothing here uses: it stays off.
ENV SPRING_AI_MCP_SERVER_ENABLED=false
COPY --from=backport /out/main.war /app/main.war
COPY --from=backport /out/provenance.json /app/backport-provenance.json
LABEL org.shn.validator.backport.class="51c76b59364b8927a40efb29232945289974ff540b53b623adc9031886bb47f5"
LABEL org.shn.validator.backport.regex-classes="f4c175e9785c74f4f3cd99e6affffb022436d730687c9faab4d52312fadcd12b"
COPY --from=hc /healthcheck /healthcheck
# The image is published: its licences and notices ship with it (licenses/NOTICE).
COPY licenses /licenses
# The pinned engine's literal Java argv; env, user and workdir come from hapi-runtime.
ENTRYPOINT ["/healthcheck", "supervise", "java", "--class-path", "/app/main.war", "-Dloader.path=main.war!/WEB-INF/classes/,main.war!/WEB-INF/,/app/extra-classes", "org.springframework.boot.loader.launch.PropertiesLauncher"]
COPY --from=igs-2.0 /packages /packages
ENV SHN_IG_LINE=2.0 \
    hapi.fhir.implementationguides.uscore.packageUrl=file:///packages/hl7.fhir.us.core-6.1.0.tgz \
    hapi.fhir.implementationguides.uscore.name=hl7.fhir.us.core \
    hapi.fhir.implementationguides.uscore.version=6.1.0 \
    hapi.fhir.implementationguides.crd.packageUrl=file:///packages/hl7.fhir.us.davinci-crd-2.0.1.tgz \
    hapi.fhir.implementationguides.crd.name=hl7.fhir.us.davinci-crd \
    hapi.fhir.implementationguides.crd.version=2.0.1 \
    hapi.fhir.implementationguides.dtr.packageUrl=file:///packages/hl7.fhir.us.davinci-dtr-2.0.1.tgz \
    hapi.fhir.implementationguides.dtr.name=hl7.fhir.us.davinci-dtr \
    hapi.fhir.implementationguides.dtr.version=2.0.1 \
    hapi.fhir.implementationguides.pas.packageUrl=file:///packages/hl7.fhir.us.davinci-pas-2.0.1.tgz \
    hapi.fhir.implementationguides.pas.name=hl7.fhir.us.davinci-pas \
    hapi.fhir.implementationguides.pas.version=2.0.1 \
    hapi.fhir.implementationguides.sdc.packageUrl=file:///packages/hl7.fhir.uv.sdc-3.0.0.tgz \
    hapi.fhir.implementationguides.sdc.name=hl7.fhir.uv.sdc \
    hapi.fhir.implementationguides.sdc.version=3.0.0 \
    hapi.fhir.implementationguides.cdex.packageUrl=file:///packages/hl7.fhir.us.davinci-cdex-2.1.0.tgz \
    hapi.fhir.implementationguides.cdex.name=hl7.fhir.us.davinci-cdex \
    hapi.fhir.implementationguides.cdex.version=2.1.0 \
    hapi.fhir.implementationguides.hrex.packageUrl=file:///packages/hl7.fhir.us.davinci-hrex-1.1.0.tgz \
    hapi.fhir.implementationguides.hrex.name=hl7.fhir.us.davinci-hrex \
    hapi.fhir.implementationguides.hrex.version=1.1.0 \
    hapi.fhir.implementationguides.shnig.packageUrl=file:///packages/shn.fhir.carry-1.0.0.tgz \
    hapi.fhir.implementationguides.shnig.name=shn.fhir.carry \
    hapi.fhir.implementationguides.shnig.version=1.0.0 \
    hapi.fhir.implementationguides.validationsupport.packageUrl=file:///packages/shn.fhir.validation-support-1.5.0.tgz \
    hapi.fhir.implementationguides.validationsupport.name=shn.fhir.validation-support \
    hapi.fhir.implementationguides.validationsupport.version=1.5.0

# Stage: 2.1-line HAPI validator with its IGs baked + loaded from file:// (offline at runtime).
FROM hapi-runtime AS hapi-2.1
# MCP server off, as in the 2.0 stage.
ENV SPRING_AI_MCP_SERVER_ENABLED=false
COPY --from=backport /out/main.war /app/main.war
COPY --from=backport /out/provenance.json /app/backport-provenance.json
LABEL org.shn.validator.backport.class="51c76b59364b8927a40efb29232945289974ff540b53b623adc9031886bb47f5"
LABEL org.shn.validator.backport.regex-classes="f4c175e9785c74f4f3cd99e6affffb022436d730687c9faab4d52312fadcd12b"
COPY --from=hc /healthcheck /healthcheck
# The image is published: its licences and notices ship with it (licenses/NOTICE).
COPY licenses /licenses
# The pinned engine's literal Java argv; env, user and workdir come from hapi-runtime.
ENTRYPOINT ["/healthcheck", "supervise", "java", "--class-path", "/app/main.war", "-Dloader.path=main.war!/WEB-INF/classes/,main.war!/WEB-INF/,/app/extra-classes", "org.springframework.boot.loader.launch.PropertiesLauncher"]
COPY --from=igs-2.1 /packages /packages
ENV SHN_IG_LINE=2.1 \
    hapi.fhir.implementationguides.uscore.packageUrl=file:///packages/hl7.fhir.us.core-7.0.0.tgz \
    hapi.fhir.implementationguides.uscore.name=hl7.fhir.us.core \
    hapi.fhir.implementationguides.uscore.version=7.0.0 \
    hapi.fhir.implementationguides.crd.packageUrl=file:///packages/hl7.fhir.us.davinci-crd-2.1.0.tgz \
    hapi.fhir.implementationguides.crd.name=hl7.fhir.us.davinci-crd \
    hapi.fhir.implementationguides.crd.version=2.1.0 \
    hapi.fhir.implementationguides.dtr.packageUrl=file:///packages/hl7.fhir.us.davinci-dtr-2.1.0.tgz \
    hapi.fhir.implementationguides.dtr.name=hl7.fhir.us.davinci-dtr \
    hapi.fhir.implementationguides.dtr.version=2.1.0 \
    hapi.fhir.implementationguides.pas.packageUrl=file:///packages/hl7.fhir.us.davinci-pas-2.1.0.tgz \
    hapi.fhir.implementationguides.pas.name=hl7.fhir.us.davinci-pas \
    hapi.fhir.implementationguides.pas.version=2.1.0 \
    hapi.fhir.implementationguides.sdc.packageUrl=file:///packages/hl7.fhir.uv.sdc-3.0.0.tgz \
    hapi.fhir.implementationguides.sdc.name=hl7.fhir.uv.sdc \
    hapi.fhir.implementationguides.sdc.version=3.0.0 \
    hapi.fhir.implementationguides.cdex.packageUrl=file:///packages/hl7.fhir.us.davinci-cdex-2.1.0.tgz \
    hapi.fhir.implementationguides.cdex.name=hl7.fhir.us.davinci-cdex \
    hapi.fhir.implementationguides.cdex.version=2.1.0 \
    hapi.fhir.implementationguides.hrex.packageUrl=file:///packages/hl7.fhir.us.davinci-hrex-1.1.0.tgz \
    hapi.fhir.implementationguides.hrex.name=hl7.fhir.us.davinci-hrex \
    hapi.fhir.implementationguides.hrex.version=1.1.0 \
    hapi.fhir.implementationguides.shnig.packageUrl=file:///packages/shn.fhir.carry-1.0.0.tgz \
    hapi.fhir.implementationguides.shnig.name=shn.fhir.carry \
    hapi.fhir.implementationguides.shnig.version=1.0.0 \
    hapi.fhir.implementationguides.validationsupport.packageUrl=file:///packages/shn.fhir.validation-support-1.5.0.tgz \
    hapi.fhir.implementationguides.validationsupport.name=shn.fhir.validation-support \
    hapi.fhir.implementationguides.validationsupport.version=1.5.0

# Stage: 2.2-line HAPI validator with its IGs baked + loaded from file:// (offline at runtime).
FROM hapi-runtime AS hapi-2.2
# MCP server off, as in the 2.0 stage.
ENV SPRING_AI_MCP_SERVER_ENABLED=false
COPY --from=backport /out/main.war /app/main.war
COPY --from=backport /out/provenance.json /app/backport-provenance.json
LABEL org.shn.validator.backport.class="51c76b59364b8927a40efb29232945289974ff540b53b623adc9031886bb47f5"
LABEL org.shn.validator.backport.regex-classes="f4c175e9785c74f4f3cd99e6affffb022436d730687c9faab4d52312fadcd12b"
COPY --from=hc /healthcheck /healthcheck
# The image is published: its licences and notices ship with it (licenses/NOTICE).
COPY licenses /licenses
# The pinned engine's literal Java argv; env, user and workdir come from hapi-runtime.
ENTRYPOINT ["/healthcheck", "supervise", "java", "--class-path", "/app/main.war", "-Dloader.path=main.war!/WEB-INF/classes/,main.war!/WEB-INF/,/app/extra-classes", "org.springframework.boot.loader.launch.PropertiesLauncher"]
COPY --from=igs-2.2 /packages /packages
ENV SHN_IG_LINE=2.2 \
    hapi.fhir.implementationguides.uscore.packageUrl=file:///packages/hl7.fhir.us.core-7.0.0.tgz \
    hapi.fhir.implementationguides.uscore.name=hl7.fhir.us.core \
    hapi.fhir.implementationguides.uscore.version=7.0.0 \
    hapi.fhir.implementationguides.crd.packageUrl=file:///packages/hl7.fhir.us.davinci-crd-2.2.1.tgz \
    hapi.fhir.implementationguides.crd.name=hl7.fhir.us.davinci-crd \
    hapi.fhir.implementationguides.crd.version=2.2.1 \
    hapi.fhir.implementationguides.dtr.packageUrl=file:///packages/hl7.fhir.us.davinci-dtr-2.2.0.tgz \
    hapi.fhir.implementationguides.dtr.name=hl7.fhir.us.davinci-dtr \
    hapi.fhir.implementationguides.dtr.version=2.2.0 \
    hapi.fhir.implementationguides.pas.packageUrl=file:///packages/hl7.fhir.us.davinci-pas-2.2.1.tgz \
    hapi.fhir.implementationguides.pas.name=hl7.fhir.us.davinci-pas \
    hapi.fhir.implementationguides.pas.version=2.2.1 \
    hapi.fhir.implementationguides.sdc.packageUrl=file:///packages/hl7.fhir.uv.sdc-4.0.0.tgz \
    hapi.fhir.implementationguides.sdc.name=hl7.fhir.uv.sdc \
    hapi.fhir.implementationguides.sdc.version=4.0.0 \
    hapi.fhir.implementationguides.cdex.packageUrl=file:///packages/hl7.fhir.us.davinci-cdex-2.1.0.tgz \
    hapi.fhir.implementationguides.cdex.name=hl7.fhir.us.davinci-cdex \
    hapi.fhir.implementationguides.cdex.version=2.1.0 \
    hapi.fhir.implementationguides.hrex.packageUrl=file:///packages/hl7.fhir.us.davinci-hrex-1.2.0.tgz \
    hapi.fhir.implementationguides.hrex.name=hl7.fhir.us.davinci-hrex \
    hapi.fhir.implementationguides.hrex.version=1.2.0 \
    hapi.fhir.implementationguides.extensions.packageUrl=file:///packages/hl7.fhir.uv.extensions.r4-5.3.0-ballot-tc1.tgz \
    hapi.fhir.implementationguides.extensions.name=hl7.fhir.uv.extensions.r4 \
    hapi.fhir.implementationguides.extensions.version=5.3.0-ballot-tc1 \
    hapi.fhir.implementationguides.cpg.packageUrl=file:///packages/hl7.fhir.uv.cpg-1.0.0.tgz \
    hapi.fhir.implementationguides.cpg.name=hl7.fhir.uv.cpg \
    hapi.fhir.implementationguides.cpg.version=1.0.0 \
    hapi.fhir.implementationguides.shnig.packageUrl=file:///packages/shn.fhir.carry-1.0.0.tgz \
    hapi.fhir.implementationguides.shnig.name=shn.fhir.carry \
    hapi.fhir.implementationguides.shnig.version=1.0.0 \
    hapi.fhir.implementationguides.validationsupport.packageUrl=file:///packages/shn.fhir.validation-support-1.5.0.tgz \
    hapi.fhir.implementationguides.validationsupport.name=shn.fhir.validation-support \
    hapi.fhir.implementationguides.validationsupport.version=1.5.0

# Final stage selection: ARG SHN_IG_LINE (declared above, before the first FROM)
# picks which of the three fully-baked hapi-<line> stages above becomes the image.
FROM hapi-${SHN_IG_LINE}
