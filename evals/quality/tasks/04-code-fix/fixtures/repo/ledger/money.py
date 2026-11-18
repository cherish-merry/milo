from decimal import Decimal


def split_amount(total, parts):
    """把金额平均分成 parts 份（单位：元，两位小数），返回列表。"""
    if parts <= 0:
        raise ValueError("parts must be positive")
    share = round(Decimal(str(total)) / parts, 2)
    return [share for _ in range(parts)]
