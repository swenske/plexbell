#!/bin/sh
set -e

[ "$1" = "configure" ] || exit 0

if command -v systemd-sysusers >/dev/null 2>&1; then
    systemd-sysusers plexbell.conf
elif ! getent passwd plexbell >/dev/null; then
    useradd --system --user-group --home-dir /var/lib/plexbell --no-create-home --shell /usr/sbin/nologin \
        --comment "plexbell notifications" plexbell
fi

# First installation: the configuration may hold tokens, only the service may read it
if [ -z "$2" ]; then
    chgrp plexbell /etc/plexbell/config.yaml
    chmod 0640 /etc/plexbell/config.yaml
fi

if [ -d /run/systemd/system ]; then
    systemctl daemon-reload >/dev/null || true
    if [ -n "$2" ]; then
        # upgrade: restart only if it was running
        systemctl try-restart plexbell.service >/dev/null || true
    fi
fi

if [ -z "$2" ]; then
    echo "plexbell: edit /etc/plexbell/config.yaml, check it with 'plexbell check', then: systemctl enable --now plexbell"
fi
exit 0
