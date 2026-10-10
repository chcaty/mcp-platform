FROM python:3.12-slim

# 平台约定：统一上海时区（日志/定时任务按 CST，不随宿主机漂移）
ENV TZ=Asia/Shanghai
RUN apt-get update && apt-get install -y --no-install-recommends tzdata \
    && ln -snf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && echo Asia/Shanghai > /etc/timezone \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /srv/mcp

COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt

COPY server.py ./

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1

# 平台要求容器内监听 0.0.0.0:<runtime.port>，并且只经平台内部网络访问。
EXPOSE 8080
CMD ["python", "server.py"]
