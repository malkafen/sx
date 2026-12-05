# sshd with tmux: TMUX=apt takes Debian's package, else a release built from source.
FROM sx-it-sshd
ARG TMUX=apt
RUN set -e; apt-get update -qq; \
 if [ "$TMUX" = apt ]; then DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux >/dev/null; \
 else DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl ca-certificates gcc make pkg-config bison \
   libevent-dev libncurses-dev >/dev/null; \
   curl -fsSL "https://github.com/tmux/tmux/releases/download/$TMUX/tmux-$TMUX.tar.gz" | tar xz -C /tmp; \
   cd "/tmp/tmux-$TMUX" && ./configure -q >/dev/null && make -s -j"$(nproc)" >/dev/null 2>&1 && make -s install >/dev/null; \
   cd / && rm -rf "/tmp/tmux-$TMUX"; \
 fi; rm -rf /var/lib/apt/lists/*; tmux -V
