# Build-only source packaging. Runtime consumers copy the WAR and provenance.
# Built from the directory above this one (cache.py passes -f), so its backport
# stage is the validator Dockerfile's, instruction for instruction: a host build
# and an image build on one Docker daemon compile the WAR once.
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
FROM scratch AS artifacts
COPY --from=backport /out/ /
