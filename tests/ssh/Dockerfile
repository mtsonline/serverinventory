# A real server with OpenSSH for tests/ssh/run.sh. BASE: the distribution.
ARG BASE
FROM ${BASE}
COPY setup.sh /setup.sh
RUN sh /setup.sh
COPY --chmod=755 start.sh /start.sh
EXPOSE 22
CMD ["/start.sh"]
