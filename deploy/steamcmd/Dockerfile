FROM debian:bookworm-slim
RUN dpkg --add-architecture i386 && apt-get update && apt-get install -y --no-install-recommends ca-certificates curl libgcc-s1:i386 libc6:i386 && rm -rf /var/lib/apt/lists/*
WORKDIR /opt/steamcmd
RUN curl --fail --location --retry 3 https://steamcdn-a.akamaihd.net/client/installer/steamcmd_linux.tar.gz -o /tmp/steamcmd.tar.gz \
 && echo 'cebf0046bfd08cf45da6bc094ae47aa39ebf4155e5ede41373b579b8f1071e7c  /tmp/steamcmd.tar.gz' | sha256sum -c - \
 && tar --no-same-owner -xzf /tmp/steamcmd.tar.gz && rm /tmp/steamcmd.tar.gz
COPY install.sh /usr/local/bin/install-steam-app
ENTRYPOINT ["/usr/local/bin/install-steam-app"]
