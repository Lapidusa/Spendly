FROM bufbuild/buf:1.76.0 AS buf
FROM golang:1.27.5
COPY --from=buf /usr/local/bin/buf /usr/local/bin/buf
RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12 && go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
COPY buf.gen.yaml run.sh /tools/
ENTRYPOINT ["sh", "/tools/run.sh"]
