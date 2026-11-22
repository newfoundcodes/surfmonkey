# Railway builds this file (railway.json says so), which lets a service come
# from this directory of the repository or of a fork. It adds nothing to the
# project's image; it only pins the tag and names what Railway needs to know.
# Railway passes service variables as build arguments, so IMAGE_TAG can be
# changed in the dashboard.
ARG IMAGE_TAG=1.0.0
FROM ghcr.io/newfoundcodes/surfmonkey:${IMAGE_TAG}

# Railway routes public traffic to the port in the PORT variable and checks the
# health of a deployment there. Set the same variable on the service.
ENV PORT=9876
EXPOSE 9876
