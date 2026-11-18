import datetime
from decimal import Decimal


def parse_expense_line(line):
    parts = [p.strip() for p in line.split(";")]
    date = datetime.datetime.strptime(parts[0], "%Y-%m-%d").date()
    amount = Decimal(parts[1])
    return {"date": date, "amount": -amount, "memo": parts[2] if len(parts) > 2 else ""}


def parse_income_line(line):
    parts = [p.strip() for p in line.split(";")]
    date = datetime.datetime.strptime(parts[0], "%Y-%m-%d").date()
    amount = Decimal(parts[1])
    return {"date": date, "amount": amount, "memo": parts[2] if len(parts) > 2 else ""}


def load(lines):
    """每行格式：kind;date;amount;memo，kind 为 expense 或 income。"""
    records = []
    for line in lines:
        if not line.strip():
            continue
        kind, rest = line.split(";", 1)
        if kind == "expense":
            records.append(parse_expense_line(rest))
        else:
            records.append(parse_income_line(rest))
    return records
