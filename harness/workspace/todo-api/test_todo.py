import pytest

from todo import TodoStore


def test_add_and_list():
    store = TodoStore()
    store.add("ブログを書く")
    store.add("デモを録画する")
    assert [i["title"] for i in store.list()] == ["ブログを書く", "デモを録画する"]


def test_get_unknown_returns_none():
    assert TodoStore().get(42) is None


def test_add_rejects_empty_title():
    with pytest.raises(ValueError):
        TodoStore().add("  ")
