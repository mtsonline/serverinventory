# Ein Server mit echtem Dienstverwalter, auf dem die Prüfung den Helfer einrichtet (tests/helper/run.sh).
ARG BASE=debian:13
FROM ${BASE}
COPY setup.sh /setup.sh
RUN sh /setup.sh
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
