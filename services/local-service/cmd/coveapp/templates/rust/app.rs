mod cove;

fn run(input: String) {
    cove::query("SELECT ? AS message", &[&input], cove::finish);
}
