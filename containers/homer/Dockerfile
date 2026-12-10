FROM b4bz/homer:v26.4.2

# A single-file bind mount pins the file's inode, and deploy's `git reset --hard`
# replaces the file, leaving Homer serving a stale config. Mounting the directory
# at /config and symlinking into it always resolves to the current file.
USER root
RUN ln -sf /config/config.yml /www/assets/config.yml
USER 1000:1000
