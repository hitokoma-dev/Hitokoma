"""Send data from your agent's runs to its Hitokoma pages, and answer their owner.

    import os
    from datetime import UTC, datetime
    from hitokoma import Hub

    hub = Hub("https://pages.example.com", key=os.environ["HITOKOMA_KEY"])
    page = hub.page("open-incidents")
    page.push(data, data_as_of=datetime.now(UTC))

The page's owner can ask the agent about it in a chat beside the page:

    for msg in page.listen():
        msg.reply(answer(msg.text))

``page.messages(action="acknowledge")`` collects a button's answers instead.
"""

from hitokoma._client import _VERSION as __version__
from hitokoma._client import HitokomaError, Hub, Message, Page

__all__ = ["HitokomaError", "Hub", "Message", "Page", "__version__"]
