import cove


def run(text):
    cove.query("SELECT ? AS message", [text], cove.finish)


cove.on_run(run)
