FROM ghcr.io/charmbracelet/vhs
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq openssh-client jq >/dev/null && rm -rf /var/lib/apt/lists/*
