FROM node:22-bookworm-slim
ENV PLAYWRIGHT_BROWSERS_PATH=/opt/chromium
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts && npx playwright install --with-deps chromium --only-shell && npm cache clean --force
COPY dashboard.mjs login.mjs main.mjs pickup.mjs relay.mjs ./
USER node
ENTRYPOINT ["node", "main.mjs"]
