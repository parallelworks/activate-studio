# The multi-user bed's Ubuntu hosts: the Studio's cluster (teamcluster) and
# ada's own machine (ada-box). Login shells besides bash, curl with the
# image's OpenSSL 3, sudo for the accounts that have it, and Python for the
# TLS front. Accounts are made at start (start), as on the Rocky Linux 8
# host, which runs the stock image. See README.md.
FROM ubuntu:24.04
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash tcsh csh curl sudo python3 ca-certificates acl \
 && rm -rf /var/lib/apt/lists/* \
 && (userdel -r ubuntu 2>/dev/null || true)
