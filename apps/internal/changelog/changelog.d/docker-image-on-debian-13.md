### Cloud and deploy

- The Docker image is based on Debian 13, and the example image with agents has Node.js 24. SSH in the image no longer knows DSA keys, and refuses an SSH config that names `ssh-dss`.
