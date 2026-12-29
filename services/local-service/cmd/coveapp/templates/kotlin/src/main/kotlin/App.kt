fun main(args: Array<String>) {
    Cove.onRun { input -> Cove.query("SELECT ? AS message", arrayOf(input), Cove::finish) }
}
