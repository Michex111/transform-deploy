/**
 * Plain names and help for the settings of `transform.yaml`. The key stays on the card as small mono text, so it can
 * still be matched to the file; a key that is not listed here is titled with itself and the server's own description.
 */
export const SETTING_LABELS: Record<string, { title: string; help: string }> = {
  "build.command": { title: "Build Command", help: "The command that builds the site, run in the build container." },
  "build.output": { title: "Output Directory", help: "The folder the build writes the finished site to." },
  "build.context": { title: "Root Directory", help: "The folder of the repository the image is built from." },
  "build.dockerfile": { title: "Dockerfile", help: "The path of the Dockerfile used to build the image." },
  "build.image": { title: "Build Image", help: "The container image a static site is built in." },
  "build.target": { title: "Build Stage", help: "The stage of a multi-stage Dockerfile to build." },
  "run.command": { title: "Start Command", help: "Replaces the image's own start command. It is split like a shell would, but never run through one." },
  "run.port": { title: "Port", help: "The port the container listens on." },
  "run.health.http": { title: "Health Check Path", help: "The path requested to decide that a new instance is up." },
  "health.path": { title: "Health Check Path", help: "The path requested to decide that a new instance is up." },
  "health.timeout": { title: "Health Check Timeout", help: "Seconds a new instance has to answer its health check." },
  "run.instance_type": { title: "Instance Size", help: "The CPU and memory each instance gets, from your plan's sizes." },
  "run.instances": { title: "Instance Count", help: "How many copies of the service run. To stop the service, suspend it instead." },
  "run.disk.mount_path": { title: "Disk Mount Path", help: "Where the persistent disk appears inside the container. A disk also needs a size." },
  "run.disk.size": { title: "Disk Size", help: "The size of the persistent disk, like 10Gi. It can grow but not shrink." },
  "run.resources.cpu": { title: "CPU Limit", help: "CPU cores the container may use." },
  "run.resources.memory": { title: "Memory Limit", help: "Memory the container may use, like 512Mi." },
};
