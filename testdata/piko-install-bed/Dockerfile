# The piko install bed's computer: one image for every case. Login shells
# that a person may use (bash, zsh, fish, and tcsh and ksh, which the
# Studio writes no line for), curl and OpenSSL 3 (the stand-in
# pw checks its manifests with it), Python for the stand-ins, and procps to
# look at what runs. Accounts are made at start (start). See README.md.
FROM ubuntu:24.04
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash zsh fish tcsh ksh curl ca-certificates openssl python3 procps acl \
 && rm -rf /var/lib/apt/lists/* \
 && userdel -r ubuntu 2>/dev/null || true
