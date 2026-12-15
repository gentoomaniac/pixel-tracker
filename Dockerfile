FROM scratch

COPY pixel-tracker /

ENTRYPOINT ["/pixel-tracker"]
