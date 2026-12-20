from prebelljobs.registry import job


@job("heartbeat")
def heartbeat():
    return 0, {"msg": "python job ok"}
