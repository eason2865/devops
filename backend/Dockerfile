# scripts/build.sh supplies a statically linked executable for both roles.
FROM scratch
COPY --chmod=0555 devops /devops
USER 65532:65532
ENTRYPOINT ["/devops"]
