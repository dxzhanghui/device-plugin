# Copyright (c) 2019-2021, NVIDIA CORPORATION.  All rights reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

ARG GOLANG_VERSION=1.23
ARG CUDA_IMAGE=cuda
ARG CUDA_VERSION=12.4.1
ARG BASE_DIST=ubuntu22.04
FROM 10.12.10.149:80/cicd/golang:${GOLANG_VERSION} as build

RUN rm -rf /etc/localtime \
        && ln -s /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
        && git config --global http.sslVerify false \
        && git config --global credential.helper store

ENV GOPROXY https://goproxy.cn,direct
ENV GOPRIVATE gitlab.yellow.virtaitech.com
ENV GOINSECURE gitlab.yellow.virtaitech.com

WORKDIR /build
COPY . .

ARG GIT_CREDENTIALS
ARG VERSION
ENV VERSION=${VERSION}
RUN echo ${GIT_CREDENTIALS} > ~/.git-credentials

RUN make


FROM nvcr.io/nvidia/${CUDA_IMAGE}:${CUDA_VERSION}-base-${BASE_DIST}

RUN sed -i 's#http://archive.ubuntu.com#http://mirrors.tuna.tsinghua.edu.cn#g' /etc/apt/sources.list \
        && apt-get update --allow-unauthenticated \
        && apt-get install -y --no-install-recommends curl tzdata \
        && echo Asia/Shanghai > /etc/timezone \
        && ln -fs /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
        && dpkg-reconfigure --frontend noninteractive tzdata \
        && rm -rf /var/lib/apt/lists/*

ENV NVIDIA_DISABLE_REQUIRE="true"
ENV NVIDIA_VISIBLE_DEVICES=all
ENV NVIDIA_DRIVER_CAPABILITIES=utility

LABEL io.k8s.display-name="NVIDIA Device Plugin"
LABEL name="NVIDIA Device Plugin"
LABEL vendor="NVIDIA"
ARG PLUGIN_VERSION="N/A"
LABEL version=${PLUGIN_VERSION}
LABEL release="N/A"
LABEL summary="NVIDIA device plugin for Kubernetes"
LABEL description="See summary"

# COPY ./LICENSE ./licenses/LICENSE

COPY --from=build /build/k8s-device-plugin /usr/bin/k8s-device-plugin

ENTRYPOINT ["k8s-device-plugin"]
