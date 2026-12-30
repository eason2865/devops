FROM alpine:3.24.4
RUN apk add --no-cache ca-certificates git python3
COPY connector.py /opt/connector.py
USER 65532:65532
ENTRYPOINT ["python3","-I","/opt/connector.py"]
