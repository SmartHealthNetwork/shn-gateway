# Offline-bake the IGs this bundle's data-HAPI validates against (US Core, CDex, HRex, and
# PAS, CRD, DTR and SDC at the 2.0 line, plus SHN's validation-support package), so a Simplifier
# outage during a boot can't fail IG load. The gateway validates what it sends here
# (FHIR_VALIDATE_URL), the QuestionnaireResponse it declares DTR's profile on included. The HL7
# packages are the validator image's 2.0 lane's (../validator/Dockerfile), at the same versions
# and digests, with the same validation-support package; that lane also loads SHN's carry
# package, which this data-HAPI does not. The data-HAPI's IG list, multitenancy and operated-CQL
# (cr.enabled) settings live in compose.eval.yml; this Dockerfile only bakes the tgz files the
# list points at (file:///).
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
COPY validator/backport /src
COPY --from=tomcat-jars /tomcat-embed-core-11.0.25.jar /tomcat-embed-el-11.0.25.jar /tomcat-embed-websocket-11.0.25.jar /src/tomcat/
RUN --network=none case "$TARGETPLATFORM" in \
      linux/arm64) source_child=sha256:7462b2c2a0576f4b5fd55848b61b00635bfefa1fd5cfdd787cab5f8f1aea8a43; compiler_child=sha256:44a2a331382456047c7a13f948847fb434b6b00ac03f4dceb28362fa386855df ;; \
      linux/amd64) source_child=sha256:ae7c5abd7b6c6c34af4142ba28b2ccf47509a2de62447a513a5561d88d41fa69; compiler_child=sha256:7b175f5978be1490586b15feee7e1ae02bf683435ff0d5ecad2f0449938ea604 ;; \
      *) exit 2 ;; \
    esac && /src/build.sh /input/main.war /out "$TARGETPLATFORM" "$source_child" "$compiler_child"

# The IG packages a build may pass as the igpackages build context
# (`--build-context igpackages=<dir>`, compose `additional_contexts`): a
# directory of <name>-<version>.tgz archives. Empty by default, so every
# package below is downloaded from the registry. Each package, from either
# source, is checked against its pinned sha256 before the image uses it, and
# IG_PACKAGES_OFFLINE=1 refuses the registry: a package the context does not
# hold then fails the build.
FROM scratch AS igpackages

FROM alpine:3 AS igs
ARG IG_PACKAGES_OFFLINE=
RUN [ "$IG_PACKAGES_OFFLINE" = 1 ] || apk add --no-cache curl
COPY --from=igpackages / /igcache/
WORKDIR /packages
RUN igfetch() { if [ -f "/igcache/$1" ]; then cp "/igcache/$1" "$1"; elif [ "$IG_PACKAGES_OFFLINE" = 1 ]; then echo "igfetch: $1 is not in the igpackages build context, and IG_PACKAGES_OFFLINE=1 refuses the registry" >&2; return 1; else curl --retry 5 --retry-delay 5 --retry-all-errors -fLSso "$1" "$2"; fi; } \
 && igfetch hl7.fhir.us.core-6.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.core/6.1.0 \
 && echo "ec096f29bc4ce8f04117dfc4ef82e7289c67a7e2188892e86288c45389d158d9  hl7.fhir.us.core-6.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-cdex-2.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-cdex/2.1.0 \
 && echo "7c950274d8128934868254e1a620dd44d63d9f62bed36edaa70018b70cd1102d  hl7.fhir.us.davinci-cdex-2.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-hrex-1.1.0.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-hrex/1.1.0 \
 && echo "a122c031bc7d285a7aff18e18462728e499043e47f3675f43d4b359884287359  hl7.fhir.us.davinci-hrex-1.1.0.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-pas-2.0.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-pas/2.0.1 \
 && echo "1ba4159f2a1ea000dfb1685601bfc902c603a1c59ce2127118ee0a7aec694218  hl7.fhir.us.davinci-pas-2.0.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-crd-2.0.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-crd/2.0.1 \
 && echo "977ac1841346de0d9b50896dddd4834175ab41c6e25a58ca12e266f95a1c17fe  hl7.fhir.us.davinci-crd-2.0.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.us.davinci-dtr-2.0.1.tgz https://packages.simplifier.net/hl7.fhir.us.davinci-dtr/2.0.1 \
 && echo "a2840c31da3277d7b78c74baf65bcbeee97ddfe4f956810bffd79d9cfe5c64f0  hl7.fhir.us.davinci-dtr-2.0.1.tgz" | sha256sum -c \
 && igfetch hl7.fhir.uv.sdc-3.0.0.tgz https://packages.simplifier.net/hl7.fhir.uv.sdc/3.0.0 \
 && echo "be5c3f0a7f82e072b40739e05fb68f3e58e44c9bd040cd901b1b55c62f23dca2  hl7.fhir.uv.sdc-3.0.0.tgz" | sha256sum -c

# The runtime base's JVM trust store without the four eMudhra emSign roots
# (CVE-2026-114820): the JRE reads lib/security/cacerts through links to
# /etc/ssl/certs/java/cacerts, and the runtime stage copies this edited store
# over it. The store comes from the same pinned base as the runtime stage.
FROM eclipse-temurin:21.0.13.1_2-jdk-jammy@sha256:d8f38a1b0dd10ea48bfdd161614157d29ef6154ca86371446dcd54cadcda8faf AS truststore
COPY --from=gcr.io/distroless/java21-debian13:nonroot@sha256:128bd878463537eef7771b50fecf68faace9089f654a2d233f1c4f344e6817d9 /etc/ssl/certs/java/cacerts /in/cacerts
COPY validator/truststore/drop-emsign-roots.sh /truststore/drop-emsign-roots.sh
RUN --network=none bash /truststore/drop-emsign-roots.sh /in/cacerts /out/cacerts

# The backported WAR on the pinned distroless Java base: a later build of the one
# upstream builds HAPI on, with the same environment apart from the JRE's version (newer
# here, of the same feature release), and without upstream's unused bundled jars.
FROM gcr.io/distroless/java21-debian13:nonroot@sha256:128bd878463537eef7771b50fecf68faace9089f654a2d233f1c4f344e6817d9
USER 65532:65532
COPY --from=truststore /out/cacerts /etc/ssl/certs/java/cacerts
WORKDIR /app
# The HAPI starter serves an MCP server by default (/mcp/messages, /sse), a second way into
# the FHIR server that nothing here uses: it stays off.
ENV SPRING_AI_MCP_SERVER_ENABLED=false
ENTRYPOINT ["java", "--class-path", "/app/main.war", "-Dloader.path=main.war!/WEB-INF/classes/,main.war!/WEB-INF/,/app/extra-classes", "org.springframework.boot.loader.launch.PropertiesLauncher"]
COPY --from=backport /out/main.war /app/main.war
COPY --from=backport /out/provenance.json /app/backport-provenance.json
LABEL org.shn.validator.backport.class="51c76b59364b8927a40efb29232945289974ff540b53b623adc9031886bb47f5"
LABEL org.shn.validator.backport.regex-classes="f4c175e9785c74f4f3cd99e6affffb022436d730687c9faab4d52312fadcd12b"
COPY --from=igs /packages /packages
COPY validator/support/shn.fhir.validation-support-1.5.0.tgz /packages/shn.fhir.validation-support-1.5.0.tgz
