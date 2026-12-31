FROM node:22-alpine

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY . .
RUN npm run build

# The API is the ch57 service in docker-compose.yml (service name "api", port 8000 inside the network).
ENV API_PROXY_TARGET=http://api:8000
EXPOSE 18057

CMD ["npx", "vite", "preview", "--host", "0.0.0.0", "--port", "18057"]
