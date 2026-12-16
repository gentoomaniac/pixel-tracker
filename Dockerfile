FROM scratch

COPY pixel-tracker /

USER 65534:65534

ENTRYPOINT ["/pixel-tracker"]
