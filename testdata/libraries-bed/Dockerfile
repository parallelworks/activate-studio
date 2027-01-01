# The libraries bed: a cluster whose accounts log in with different shells,
# a stand-in for the platform (pw-stand) that holds keys, cluster names and
# sharing as the platform does, and a served Studio with sign-in, run as the
# cluster's owner. See README.md.
FROM ubuntu:24.04
RUN apt-get update \
 && apt-get install -y --no-install-recommends bash dash zsh csh tcsh acl ca-certificates python3 \
 && rm -rf /var/lib/apt/lists/* \
 && userdel -r ubuntu 2>/dev/null || true
# olivia owns the cluster and runs the Studio. Each other account has its
# own login shell; gil and hal have an rc file that prints when it is read.
RUN set -e; \
  for u in olivia:2001:/bin/bash bob:2002:/usr/bin/tcsh cy:2003:/usr/bin/csh dot:2004:/usr/bin/zsh \
           fay:2005:/bin/sh gil:2006:/bin/bash hal:2007:/usr/bin/tcsh eve:2008:/bin/bash \
           ivy:2009:/bin/bash quinn:2010:/bin/bash; do \
    n=${u%%:*}; r=${u#*:}; i=${r%%:*}; s=${r#*:}; \
    groupadd -g $i $n; useradd -m -u $i -g $n -s $s $n; chmod 700 /home/$n; \
  done; \
  printf 'echo "Welcome to the cluster, $USER"\n' >> /home/gil/.bashrc; \
  printf 'echo "Welcome to the cluster"\n' > /home/hal/.tcshrc; chown hal:hal /home/hal/.tcshrc; \
  mkdir -p /srv/studio/kb /srv/studio/index /srv/studio/data /srv/stand; \
  chown -R olivia:olivia /srv/studio; chmod 700 /srv/studio
COPY start /opt/bed/start
RUN chmod 755 /opt/bed/start
CMD ["/opt/bed/start"]
