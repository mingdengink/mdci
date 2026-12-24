"""Remove only older SWR tags after a successful, confirmed deployment."""
import logging
import os
import re
from pathlib import Path


def version(tag):
    if re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag):
        return tuple(map(int, tag[1:].split(".")))


def obsolete(tags, keep, source, digest):
    current = version(source)
    if (not current or not 1 <= len(keep) <= 2 or digest not in keep
            or not all(re.fullmatch("sha256:[0-9a-f]{64}", d) for d in keep)
            or not set(keep) <= set(tags.values()) or tags.get(source) != digest):
        raise ValueError("Invalid retention state")
    for tag, sha in tags.items():
        prior = version(tag)
        if sha not in keep and ((prior and prior < current) or re.fullmatch(r"check-[0-9]+-[0-9]+", tag)):
            yield tag, sha


def list_tags(fetch):
    tags = {}
    while True:
        page = fetch(len(tags))
        rows = page.body or []
        size = len(tags)
        tags.update((t.tag, t.digest) for t in rows)
        if len(tags) != size + len(rows):
            raise ValueError("Registry listing changed during pagination")
        if not rows or (len(tags) >= int(page.content_range.split("/")[-1])
                        if page.content_range else len(rows) < 100):
            return tags


def cleanup():
    from huaweicloudsdkcore.auth.credentials import BasicCredentials
    from huaweicloudsdkswr.v2 import (SwrClient, ListRepositoryTagsRequest,
                                     ShowRepoTagRequest, DeleteRepoTagRequest)
    from huaweicloudsdkswr.v2.region.swr_region import SwrRegion
    repo = os.environ["PROJECT"]
    if repo in ("kserver", "kmanager"):
        repo = "kaoyan_" + repo[1:]
    elif repo not in ("manager", "server", "client", "website", "aistudio"):
        raise ValueError("Unknown project")
    else:
        repo = "tutor_" + repo
    keep = (Path(os.environ["RUNNER_TEMP"]) / "retain.txt").read_text().splitlines()
    auth = BasicCredentials(os.environ["SWR_AK"], os.environ["SWR_SK"])
    client = SwrClient.new_builder().with_credentials(auth).with_region(SwrRegion.value_of("ap-southeast-1")).build()
    tags = list_tags(lambda offset: client.list_repository_tags(
        ListRepositoryTagsRequest("mingdeng", repo, limit=100, offset=offset)))
    for tag, sha in obsolete(tags, keep, os.environ["SOURCE"], os.environ["DIGEST"]):
        if client.show_repo_tag(ShowRepoTagRequest("mingdeng", repo, tag)).digest != sha:
            raise ValueError("Tag changed during cleanup")
        client.delete_repo_tag(DeleteRepoTagRequest("mingdeng", repo, tag))


if __name__ == "__main__":
    logging.disable(logging.CRITICAL)
    try:
        cleanup()
    except Exception:
        raise SystemExit("Registry cleanup failed after deployment") from None
