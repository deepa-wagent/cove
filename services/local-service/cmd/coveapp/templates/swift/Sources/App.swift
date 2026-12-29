func run(_ input: String) {
    Cove.query("SELECT ? AS message", [input], done: Cove.finish)
}
