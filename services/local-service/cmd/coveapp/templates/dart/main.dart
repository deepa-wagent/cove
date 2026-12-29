import 'cove.dart' as cove;

void main() {
  cove.onRun((text) {
    cove.query('SELECT ? AS message', [text], cove.finish);
  });
}
