"""デモ用の小さな TODO ストア。"""


class TodoStore:
    """TODO をメモリ上に保存する。"""

    def __init__(self):
        self._items = {}
        self._next_id = 1

    def add(self, title: str) -> int:
        """TODO を追加して ID を返す。"""
        if not title.strip():
            raise ValueError("title is empty")
        item_id = self._next_id
        self._items[item_id] = {"id": item_id, "title": title, "done": False}
        self._next_id += 1
        return item_id

    def get(self, item_id: int):
        """ID の TODO を返す。なければ None。"""
        return self._items.get(item_id)

    def list(self):
        """すべての TODO を追加順に返す。"""
        return list(self._items.values())
